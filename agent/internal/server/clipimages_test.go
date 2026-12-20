// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orbit/internal/auth"
	"orbit/internal/config"
	"orbit/internal/model"
)

// synthPNG is a w×h PNG: a gradient seeded by seed, or noise (incompressible) when noisy.
func synthPNG(t *testing.T, w, h int, seed byte, noisy bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(uint64(seed), 7))
	for y := range h {
		for x := range w {
			if noisy {
				img.Set(x, y, color.NRGBA{byte(r.UintN(256)), byte(r.UintN(256)), byte(r.UintN(256)), 255})
			} else {
				img.Set(x, y, color.NRGBA{byte(x) + seed, byte(y), seed, 255})
			}
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func mustKey(t *testing.T, data []byte) string {
	t.Helper()
	img, err := decodeClipImage(data)
	if err != nil {
		t.Fatal(err)
	}
	return pixelKey(img)
}

// staged lists the uploads waiting in the feature server's files folder.
func staged(t *testing.T, f *feat) []string {
	t.Helper()
	entries, _ := os.ReadDir(f.srv.filesDir())
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// phoneMsgs is what waits in phone1's inbox on the feature server.
func phoneMsgs(f *feat, typ string) []model.Msg { return msgsFor(f, "phone1", typ) }

func msgsFor(f *feat, id, typ string) []model.Msg {
	f.srv.inbox.mu.Lock()
	defer f.srv.inbox.mu.Unlock()
	var out []model.Msg
	if in := f.srv.inbox.m[id]; in != nil {
		for _, q := range in.msgs {
			if q.msg.Type == typ {
				out = append(out, q.msg)
			}
		}
	}
	return out
}

// A PNG with only its header changed to w×h (CRC fixed): too big to decode, cheap to make.
func bigHeader(t *testing.T, w, h uint32) []byte {
	b := synthPNG(t, 1, 1, 0, false)
	binary.BigEndian.PutUint32(b[16:], w)
	binary.BigEndian.PutUint32(b[20:], h)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

// Sizes: a small PNG goes as it is; one over 8 MB is halved until it fits; over 16 MP or not a PNG it is refused.
func TestClipImageSizes(t *testing.T) {
	small := synthPNG(t, 64, 48, 1, false)
	img, err := decodeClipImage(small)
	if err != nil {
		t.Fatal(err)
	}
	data, fit, err := fitClipImage(small, img)
	if err != nil || !bytes.Equal(data, small) || fit != img {
		t.Fatalf("small image changed: %v", err)
	}

	noise := synthPNG(t, 1800, 1700, 2, true) // ≈ 9 MB of incompressible pixels
	if len(noise) <= clipImageMax {
		t.Fatalf("test image only %d bytes", len(noise))
	}
	img, _ = decodeClipImage(noise)
	data, fit, err = fitClipImage(noise, img)
	if err != nil || len(data) > clipImageMax || fit.Bounds().Dx() != 900 || fit.Bounds().Dy() != 850 {
		t.Fatalf("halved: %d bytes %v %v", len(data), fit.Bounds(), err)
	}
	if got, err := decodeClipImage(data); err != nil || got.Bounds() != fit.Bounds() {
		t.Fatalf("halved PNG unreadable: %v", err)
	}

	if _, err := decodeClipImage(bigHeader(t, 6000, 5000)); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("30 MP image: %v", err)
	}
	if _, err := decodeClipImage([]byte("GIF89a…")); err == nil {
		t.Fatal("not a PNG decoded")
	}

	th := clipThumb(fit)
	if !strings.HasPrefix(th, "data:image/png;base64,") || len(th) > clipThumbMax {
		t.Fatalf("thumbnail %d bytes", len(th))
	}
}

// Sending: an image-only clip is staged once and announced as a clipboard Msg with a reference, never twice
// (echo), never when text is on the clipboard too, never with images off, and it lands in the history.
func TestClipImageSyncOut(t *testing.T) {
	f := newFeat(t, nil)
	f.srv.reg.AddReport(model.Report{ID: "phone1", Name: "Pixel", Kind: "phone"}) // its inbox gets messages
	pic := synthPNG(t, 80, 60, 3, false)
	copyImg := func(text string, img []byte) {
		f.desk.mu.Lock()
		f.desk.snap, f.desk.img = text, img
		f.desk.mu.Unlock()
		f.srv.clipboardChanged()
		f.clock.fire() // the debounce (and nothing else is pending)
	}

	copyImg("", pic)
	files := staged(t, f)
	if len(files) != 1 || !strings.HasSuffix(files[0], "-"+clipImageName) {
		t.Fatalf("staged %v", files)
	}
	ms := phoneMsgs(f, model.MsgClipboard)
	if len(ms) != 1 {
		t.Fatalf("%d clipboard msgs for the phone", len(ms))
	}
	var b model.ClipboardBody
	if err := json.Unmarshal(ms[0].Body, &b); err != nil || b.Image == nil || !b.Auto || b.Text != "" {
		t.Fatalf("body %+v %v", b, err)
	}
	sum := sha256.Sum256(pic)
	if b.Hash != mustKey(t, pic) || b.Image.Via != "self1" || b.Image.Size != int64(len(pic)) ||
		b.Image.SHA256 != hex.EncodeToString(sum[:]) || b.Image.Width != 80 || b.Image.Height != 60 ||
		!strings.HasPrefix(files[0], b.Image.FileID+"-") {
		t.Fatalf("reference %+v", b.Image)
	}
	if len(ms[0].Body) > 1024 {
		t.Fatalf("the Msg carries %d bytes: the image went inline", len(ms[0].Body))
	}

	// The same image again (our listener, or the user copying it twice): nothing new goes out.
	out := func() int { return len(phoneMsgs(f, model.MsgClipboard)) }
	copyImg("", pic)
	if out() != 1 {
		t.Fatal("the same image went out twice")
	}
	// Text wins over an image on the same clip (a spreadsheet's cells come with a picture of them).
	copyImg("A1\tB1", synthPNG(t, 20, 20, 4, false))
	if ms := phoneMsgs(f, model.MsgClipboard); len(ms) != 2 || strings.Contains(string(ms[1].Body), `"image"`) {
		t.Fatalf("text and image: %d msgs", len(ms))
	}
	// Images off: neither sent nor kept.
	f.cfg.Update(func(c *config.Config) error { c.ClipImagesOff = true; return nil })
	copyImg("", synthPNG(t, 20, 20, 5, false))
	if out() != 2 {
		t.Fatal("image sent with images off")
	}
	h := f.srv.clips()
	h.mu.Lock()
	n, first := len(h.list.items), h.list.items[len(h.list.items)-1]
	h.mu.Unlock()
	if n != 2 || !first.image() || first.W != 80 || first.From != "self1" {
		t.Fatalf("history: %d items, oldest %+v", n, first)
	}

	// The staged copy is deleted once its receivers had their time.
	f.cfg.Update(func(c *config.Config) error { c.ClipImagesOff = false; return nil })
	copyImg("", synthPNG(t, 30, 30, 6, false))
	if len(staged(t, f)) != 1 || out() != 3 {
		t.Fatalf("staged %v", staged(t, f))
	}
	f.clock.fire() // the TTL timer
	if left := staged(t, f); len(left) != 0 {
		t.Fatalf("staged copies left %v", left)
	}

	// Nobody paired: nothing is staged at all.
	f.cfg.Update(func(c *config.Config) error { c.Devices = nil; return nil })
	copyImg("", synthPNG(t, 30, 30, 7, false))
	if len(staged(t, f)) != 0 {
		t.Fatal("staged with nobody to send to")
	}
}

// Receiving: the image is fetched (here from this PC's own uploads: a phone's upload), checked, put on the clipboard
// and remembered so the listener doesn't send it back; bad references, senders without the permission, auto
// clips with sync off and a wrong checksum change nothing.
func TestClipImageReceive(t *testing.T) {
	f := newFeat(t, nil)
	f.srv.reg.AddReport(model.Report{ID: "phone1", Name: "Pixel", Kind: "phone"}) // its inbox gets messages
	asked := stubConsent(t, true)
	pic := synthPNG(t, 50, 40, 8, false)
	// refBy: an upload of data by device owner here (a phone's image clip names its own upload).
	refBy := func(owner string, data []byte) *model.ClipImage {
		id, n, err := f.srv.stageBytes("Clipboard.png", data)
		if err != nil {
			t.Fatal(err)
		}
		if owner != "" {
			f.srv.noteUpload(id, owner)
		}
		sum := sha256.Sum256(data)
		return &model.ClipImage{FileID: id, Via: "self1", Size: n, SHA256: hex.EncodeToString(sum[:]), Width: 50, Height: 40}
	}
	ref := func(data []byte) *model.ClipImage { return refBy("phone1", data) }
	sets := func() int { f.desk.mu.Lock(); defer f.desk.mu.Unlock(); return f.desk.isets }

	f.srv.receiveClipImage(model.ClipboardBody{Auto: true, Hash: mustKey(t, pic), Image: ref(pic)}, "phone1", "", "Pixel")
	waitFor(t, "the image on the clipboard", func() bool { return sets() == 1 })
	if !bytes.Equal(f.desk.img, pic) || len(f.desk.all()) != 0 {
		t.Fatalf("applied %d bytes, %d notes", len(f.desk.img), len(f.desk.all()))
	}
	// Our listener sees it: not sent back out.
	f.srv.syncClipImage(f.cfg.Get())
	if len(phoneMsgs(f, model.MsgClipboard)) != 0 {
		t.Fatal("received image echoed back")
	}
	// The same image again: not even fetched.
	f.srv.receiveClipImage(model.ClipboardBody{Auto: true, Hash: mustKey(t, pic), Image: ref(pic)}, "phone1", "", "Pixel")

	// Sent on purpose: a quiet notification names the sender; kept in the history.
	pic2 := synthPNG(t, 50, 40, 9, false)
	f.srv.receiveClipImage(model.ClipboardBody{Image: ref(pic2)}, "phone1", "", "Pixel")
	waitFor(t, "the second image", func() bool { return sets() == 2 })
	if n := f.desk.all(); len(n) != 1 || n[0].Device != "Pixel" || n[0].Title != "Image copied to the clipboard" || n[0].Text != "50 × 40" {
		t.Fatalf("notes %+v", n)
	}
	h := f.srv.clips()
	h.mu.Lock()
	top := h.list.items[0]
	h.mu.Unlock()
	if !top.image() || top.From != "phone1" || top.FromName != "Pixel" || top.Key != mustKey(t, pic2) {
		t.Fatalf("history top %+v", top)
	}

	refused := func(what string, b model.ClipboardBody, from, relayedBy string) {
		t.Helper()
		before := sets()
		f.srv.receiveClipImage(b, from, relayedBy, "X")
		time.Sleep(30 * time.Millisecond)
		if sets() != before {
			t.Fatalf("%s: applied", what)
		}
	}
	pic3 := synthPNG(t, 10, 10, 10, false)
	bad := ref(pic3)
	bad.SHA256 = strings.Repeat("0", 64)
	refused("wrong checksum", model.ClipboardBody{Image: bad}, "phone1", "")
	other := ref(pic3)
	other.Via = "pc9" // neither this PC, the sender nor the relaying PC
	refused("via elsewhere", model.ClipboardBody{Image: other}, "phone1", "")
	big := ref(pic3)
	big.Size = clipImageMax + 1
	refused("too big", model.ClipboardBody{Image: big}, "phone1", "")
	refused("unpaired sender", model.ClipboardBody{Image: ref(pic3)}, "stranger", "")
	noSum := ref(pic3)
	noSum.SHA256 = ""
	refused("no checksum", model.ClipboardBody{Image: noSum}, "phone1", "")
	refused("someone else's upload", model.ClipboardBody{Image: refBy("lap1", pic3)}, "phone1", "")
	refused("an upload of nobody's (this PC's own staged clip)", model.ClipboardBody{Image: refBy("", pic3)}, "phone1", "")
	f.cfg.Update(func(c *config.Config) error { c.Devices[1].Perms[auth.PermClipboard] = auth.Ask; return nil })
	refused("auto clip from an ask device", model.ClipboardBody{Auto: true, Image: refBy("lap1", pic3)}, "lap1", "")
	if *asked != 0 {
		t.Fatal("automatic image prompted")
	}
	f.cfg.Update(func(c *config.Config) error { c.ClipboardSync = false; return nil })
	refused("auto clip, sync off", model.ClipboardBody{Auto: true, Image: ref(pic3)}, "phone1", "")
	f.cfg.Update(func(c *config.Config) error { c.ClipboardSync, c.ClipImagesOff = true, true; return nil })
	refused("images off", model.ClipboardBody{Image: ref(pic3)}, "phone1", "")
}

// A newer clip that arrives while an image is still being fetched wins: the image isn't applied over it.
func TestClipImageYieldsToNewerClip(t *testing.T) {
	f := newFeat(t, nil)
	f.srv.reg.AddReport(model.Report{ID: "phone1", Name: "Pixel", Kind: "phone"}) // its inbox gets messages
	pic := synthPNG(t, 12, 12, 11, false)
	img, _ := decodeClipImage(pic)
	gen := f.srv.clip.bump()
	f.srv.receiveClip(model.ClipboardBody{Text: "newer", Auto: true}, "phone1", "Pixel")
	f.srv.applyClipImage(pic, img, gen, "phone1", "Pixel", false, true)
	if f.desk.isets != 0 || f.desk.clip != "newer" {
		t.Fatalf("stale image applied: %d sets, clip %q", f.desk.isets, f.desk.clip)
	}
}

// History: images count against their own limits (10, 40 MB; pins never dropped), equal pixels are one clip, the
// PNG is kept apart (sealed on disk) and comes back for copy and send; images off forgets them.
func TestClipHistoryImages(t *testing.T) {
	var l clipList
	thumb := "data:image/png;base64,AAAA"
	for i := range 12 {
		l.add(ClipItem{Kind: clipKindImage, Key: "px:" + string(rune('a'+i)), Thumb: thumb, Bytes: 1 << 20})
	}
	imgs := 0
	for _, x := range l.items {
		if x.image() {
			imgs++
		}
	}
	if imgs != clipImageKeep || l.items[0].Key != "px:l" {
		t.Fatalf("%d images kept, newest %q", imgs, l.items[0].Key)
	}
	l.pin(l.items[9].ID, true) // the oldest kept: stays
	for i := range 3 {
		l.add(ClipItem{Kind: clipKindImage, Key: "px:big" + string(rune('0'+i)), Thumb: thumb, Bytes: clipImageMax})
	}
	size, pinned := 0, false
	for _, x := range l.items {
		size += x.Bytes
		pinned = pinned || x.Pinned && x.Key == "px:c"
	}
	if size > clipImageAll || !pinned {
		t.Fatalf("%d bytes of images, pin kept %v", size, pinned)
	}
	if l.add(ClipItem{Kind: clipKindImage, Key: "px:x", Thumb: "https://evil/x.png", Bytes: 10}) ||
		l.add(ClipItem{Kind: clipKindImage, Thumb: thumb, Bytes: 10}) || l.add(ClipItem{Kind: "video", Text: "x"}) {
		t.Fatal("a bad image clip was kept")
	}
	if got := l.find("screenshot"); len(got) == 0 || !got[0].image() {
		t.Fatal("images aren't found by \"screenshot\"")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, clipFile)
	vault := &rot13Vault{}
	old := clipStorage
	clipStorage = func(*Server) (string, clipVault) { return path, vault }
	t.Cleanup(func() { clipStorage = old })
	f := newFeat(t, nil)
	f.srv.reg.AddReport(model.Report{ID: "phone1", Name: "Pixel", Kind: "phone"}) // its inbox gets messages
	pic := synthPNG(t, 40, 30, 12, false)
	img, _ := decodeClipImage(pic)
	f.srv.recordClipImage(pic, img, "phone1", "Pixel")
	f.srv.recordClipImage(pic, img, "phone1", "Pixel") // the same pixels: one clip
	h := f.srv.clips()
	h.mu.Lock()
	n, id := len(h.list.items), h.list.items[0].ID
	h.mu.Unlock()
	blob := filepath.Join(dir, clipBlobDir, id+".bin")
	raw, err := os.ReadFile(blob)
	if n != 1 || err != nil || bytes.Contains(raw, pic[16:64]) || !bytes.HasPrefix(raw, []byte("VLT1")) {
		t.Fatalf("%d clips, blob %d bytes %v", n, len(raw), err)
	}

	w := as(localPeer, f.srv.getClips, "GET", "/api/clips?q=image", "", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"kind":"image"`) || !strings.Contains(w.Body.String(), `"thumb":"data:image/png;base64,`) ||
		!strings.Contains(w.Body.String(), `"images":true`) {
		t.Fatalf("list %s", w.Body)
	}
	if w := asPath(localPeer, f.srv.copyClip, "POST", "/api/clips/"+id+"/copy", "", map[string]string{"id": id}); w.Code != http.StatusOK || !bytes.Equal(f.desk.img, pic) {
		t.Fatalf("copy %d %s", w.Code, w.Body)
	}
	if f.srv.clip.remember(pixelKey(img)) {
		t.Fatal("a copied image would be synced again")
	}
	if w := asPath(localPeer, f.srv.sendClip, "POST", "/api/clips/"+id+"/send", `{"to":"*"}`, map[string]string{"id": id}); w.Code != http.StatusOK {
		t.Fatalf("send %d %s", w.Code, w.Body)
	}
	if ms := phoneMsgs(f, model.MsgClipboard); len(ms) != 1 || !strings.Contains(string(ms[0].Body), `"image":{`) {
		t.Fatalf("sent %+v", ms)
	}

	// Deleted: its file goes with the next save. Images off: every image clip is forgotten.
	asPath(localPeer, f.srv.deleteClip, "DELETE", "/api/clips/"+id, "", map[string]string{"id": id})
	f.clock.fire()
	if _, err := os.Stat(blob); !os.IsNotExist(err) {
		t.Fatalf("blob left: %v", err)
	}
	f.srv.recordClipImage(pic, img, "phone1", "Pixel")
	f.srv.recordClip("text stays", "phone1", "Pixel")
	if w := as(localPeer, f.srv.putClipSettings, "PUT", "/api/clips/settings", `{"images":false}`, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"images":false`) {
		t.Fatalf("settings %d %s", w.Code, w.Body)
	}
	f.clock.fire()
	h.mu.Lock()
	left := texts(h.list.items)
	h.mu.Unlock()
	if len(left) != 1 || left[0] != "text stays" {
		t.Fatalf("left %q", left)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, clipBlobDir)); len(entries) != 0 {
		t.Fatalf("blobs left %d", len(entries))
	}
	f.srv.forgetClips()
	if _, err := os.Stat(filepath.Join(dir, clipBlobDir)); !os.IsNotExist(err) {
		t.Fatal("blob folder left after forget")
	}
}

// Sending this PC's clipboard on purpose (dashboard, tray): an image goes when there is no text.
func TestClipImageManualSend(t *testing.T) {
	f := newFeat(t, nil)
	f.srv.reg.AddReport(model.Report{ID: "phone1", Name: "Pixel", Kind: "phone"}) // its inbox gets messages
	f.desk.img = synthPNG(t, 16, 16, 13, false)
	w := as(localPeer, f.srv.postClipboard, "POST", "/api/clipboard", `{"to":"*"}`, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Image sent") {
		t.Fatalf("post %d %s", w.Code, w.Body)
	}
	ms := phoneMsgs(f, model.MsgClipboard)
	if len(ms) != 1 || strings.Contains(string(ms[0].Body), `"auto"`) || ms[0].Origin != model.OriginLocal {
		t.Fatalf("msgs %+v", ms)
	}
	f.desk.img = nil
	if w := as(localPeer, f.srv.postClipboard, "POST", "/api/clipboard", `{"to":"*"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("empty clipboard %d", w.Code)
	}
}

// The pixel key is part of the wire format (PROTOCOL 41 `hash`): the phone computes the same (ClipImagesTest.kt).
func TestClipImagePixelKeyVector(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.NRGBA{255, 0, 0, 255})
	img.Set(1, 0, color.NRGBA{0, 255, 0, 255})
	img.Set(0, 1, color.NRGBA{0, 0, 255, 255})
	img.Set(1, 1, color.NRGBA{10, 20, 30, 255})
	if k := pixelKey(img); k != "px:c15fab167d9e81195297ee195e0a169a774efff87c545d8ecb57290650facae7" {
		t.Fatalf("key %s", k)
	}
}

// Only the devices whose clipboard permission is "allow" get an image clip, each its own Msg, and only they may
// download the staged PNG — not a device with files allowed but clipboard denied, not after it expired. A phone's
// own image clip (its upload, announced here) becomes such a clip too: the PCs it is relayed to, not the phone.
func TestClipImageDownloadGrants(t *testing.T) {
	f := newFeat(t, nil)
	f.srv.reg.AddReport(model.Report{ID: "phone1", Name: "Pixel", Kind: "phone"})
	f.cfg.Update(func(c *config.Config) error {
		c.Devices[1].Perms[auth.PermClipboard] = auth.Deny // the laptop: files allowed, clipboard denied
		c.Devices[1].Perms[auth.PermFiles] = auth.Allow
		return nil
	})
	pic := synthPNG(t, 24, 24, 20, false)
	img, _ := decodeClipImage(pic)
	if err := f.srv.sendClipImage("", []string{model.MsgToAll}, pic, img, true); err != nil {
		t.Fatal(err)
	}
	ms := phoneMsgs(f, model.MsgClipboard)
	if len(ms) != 1 || ms[0].To != "phone1" {
		t.Fatalf("msgs %+v", ms)
	}
	var b model.ClipboardBody
	json.Unmarshal(ms[0].Body, &b)
	id := b.Image.FileID
	plain, _, _ := f.srv.stageBytes("notes.txt", []byte("hello")) // an ordinary upload: files permission as before

	lap := &auth.Peer{DeviceID: "lap1", Name: "Laptop", Kind: "laptop"}
	stranger := &auth.Peer{DeviceID: "pc9", Name: "Other", Kind: "pc"}
	get := func(p *auth.Peer, file string) int {
		return asPath(p, f.srv.downloadFile, "GET", "/api/files/"+file, "", map[string]string{"fileId": file}).Code
	}
	for _, c := range []struct {
		name string
		peer *auth.Peer
		file string
		want int
	}{
		{"recipient", phonePeer, id, http.StatusOK},
		{"files allowed, clipboard denied", lap, id, http.StatusNotFound},
		{"another device", stranger, id, http.StatusNotFound},
		{"plain upload, files allowed", lap, plain, http.StatusOK},
	} {
		if got := get(c.peer, c.file); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	f.now = f.now.Add(clipImageTTL + time.Second)
	if got := get(phonePeer, id); got != http.StatusNotFound {
		t.Errorf("expired: %d", got)
	}
	f.clock.fire()
	if _, _, found := f.srv.findFile(id); found {
		t.Error("expired clip still on disk")
	}

	// Nobody allowed: nothing staged, an error for a manual send.
	f.cfg.Update(func(c *config.Config) error { c.Devices[0].Perms[auth.PermClipboard] = auth.Deny; return nil })
	if err := f.srv.sendClipImage("", []string{model.MsgToAll}, pic, img, false); err == nil {
		t.Error("sent with nobody allowed")
	}

	// A phone's image clip in its own upload: the laptop (clipboard allowed again) may fetch it, the phone itself not.
	f.cfg.Update(func(c *config.Config) error {
		c.Devices[0].Perms[auth.PermClipboard] = auth.Allow
		c.Devices[1].Perms[auth.PermClipboard] = auth.Allow
		return nil
	})
	up, n, _ := f.srv.stageBytes("Clipboard.png", pic)
	f.srv.noteUpload(up, "phone1")
	sum := sha256.Sum256(pic)
	f.srv.receiveClipImage(model.ClipboardBody{Image: &model.ClipImage{FileID: up, Via: "self1", Size: n, SHA256: hex.EncodeToString(sum[:])}}, "phone1", "", "Pixel")
	if get(lap, up) != http.StatusOK || get(phonePeer, up) != http.StatusNotFound {
		t.Errorf("phone's clip: laptop %d, phone %d", get(lap, up), get(phonePeer, up))
	}
}

// Memory: 16-bit PNGs and images over 16 MP are refused before decoding; RGBA images are scaled without a copy.
func TestClipImageDecodeLimits(t *testing.T) {
	deep := image.NewNRGBA64(image.Rect(0, 0, 4, 4))
	var b bytes.Buffer
	png.Encode(&b, deep)
	if _, err := decodeClipImage(b.Bytes()); err == nil || !strings.Contains(err.Error(), "16-bit") {
		t.Fatalf("16-bit PNG: %v", err)
	}
	if _, err := decodeClipImage(bigHeader(t, 5000, 3500)); err == nil { // 17.5 MP
		t.Fatal("17.5 MP image decoded")
	}
	rgba := image.NewRGBA(image.Rect(10, 10, 30, 30))
	for i := range rgba.Pix {
		rgba.Pix[i] = 200
	}
	if got, ok := scaleImage(rgba, 5, 5).(*image.RGBA); !ok || got.Bounds().Dx() != 5 || got.Pix[0] != 200 {
		t.Fatalf("scaled RGBA %T", scaleImage(rgba, 5, 5))
	}
	gray := image.NewGray(image.Rect(0, 0, 8, 8))
	if got, ok := scaleImage(gray, 2, 2).(*image.NRGBA); !ok || got.Bounds().Dx() != 2 {
		t.Fatal("gray image not scaled")
	}
}

// Pinning an image past 10 pinned images or 40 MB is refused, so pinned images can't grow the history past it.
func TestClipPinImageBudget(t *testing.T) {
	var l clipList
	thumb := "data:image/png;base64,AAAA"
	for i := range 6 {
		l.add(ClipItem{Kind: clipKindImage, Key: "px:" + string(rune('a'+i)), Thumb: thumb, Bytes: clipImageMax})
	}
	var ids []string
	for _, x := range l.items {
		ids = append(ids, x.ID)
	}
	if len(ids) != 5 { // 5 × 8 MB = 40 MB
		t.Fatalf("%d images kept", len(ids))
	}
	for _, id := range ids {
		if _, _, err := l.pin(id, true); err != nil {
			t.Fatalf("pin: %v", err)
		}
	}
	l.add(ClipItem{Kind: clipKindImage, Key: "px:z", Thumb: thumb, Bytes: 1 << 20})
	l.add(ClipItem{Text: "text pins still work"})
	if len(l.items) != 6 || l.items[0].Text == "" {
		t.Fatalf("items %d", len(l.items))
	}
	small := ClipItem{Kind: clipKindImage, Key: "px:small", Thumb: thumb, Bytes: 10}
	l.add(small)
	if len(l.items) != 6 {
		t.Fatalf("unpinned image kept beyond the budget: %d items", len(l.items))
	}
	if _, _, err := l.pin(l.items[0].ID, true); err != nil {
		t.Fatalf("pin text: %v", err)
	}
	size := 0
	for _, x := range l.items {
		size += x.Bytes
	}
	if size > clipImageAll {
		t.Fatalf("%d bytes of images", size)
	}
	// add and trim keep every image within the budget, pinned ones counted, so pin can't break it; should a list
	// ever hold more (an old or edited file), pinning one more is refused and trim drops the oldest pinned images.
	var over clipList
	for i := range 7 { // 6 pinned: 48 MB
		over.items = append(over.items, ClipItem{ID: fmt.Sprintf("%016x", i), Kind: clipKindImage, Key: fmt.Sprint(i), Thumb: thumb,
			Bytes: clipImageMax, Pinned: i > 0})
	}
	if _, _, err := over.pin(over.items[0].ID, true); !errors.Is(err, errImagePinsFull) {
		t.Fatalf("pin past the budget: %v", err)
	}
	over.trim()
	n, size := over.pinnedImages()
	if n != 5 || size > clipImageAll || over.items[len(over.items)-1].Key != "5" {
		t.Fatalf("trimmed to %d pinned images, %d bytes, oldest %q", n, size, over.items[len(over.items)-1].Key)
	}
}
