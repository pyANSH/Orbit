// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"
)

// These need a real Windows desktop: ORBIT_PROBE=webcam runs the decoder and the virtual camera (OBS Studio installed,
// not running its camera; Edge installed), ORBIT_PROBE=camera opens this PC's first camera for a moment.

// bars is a w×h picture with its left half dark (luma 60) and its right half bright (180), and a reddish chroma.
func bars(w, h int) []byte {
	b := make([]byte, w*h*3/2)
	for y := range h {
		fill(b[y*w:y*w+w/2], 60)
		fill(b[y*w+w/2:(y+1)*w], 180)
	}
	for i := w * h; i < len(b); i += 2 {
		b[i], b[i+1] = 110, 170
	}
	return b
}

func lumaNear(a byte, b, off int) bool { return int(a) >= b-off && int(a) <= b+off }

func TestProbeDecoder(t *testing.T) {
	if os.Getenv("ORBIT_PROBE") != "webcam" {
		t.Skip("ORBIT_PROBE=webcam")
	}
	for _, size := range [][2]int{{1280, 720}, {1920, 1080}, {720, 1280}} {
		w, h := size[0], size[1]
		enc, err := OpenH264(EncoderOptions{W: w, H: h, FPS: 30, Kbps: 3000})
		if err != nil {
			t.Fatal(err)
		}
		dec, err := OpenH264Decoder(w, h, 30)
		if err != nil {
			t.Fatal(err)
		}
		src := bars(w, h)
		var last *Picture
		got, longest := 0, time.Duration(0)
		for i := range 60 {
			at := time.Duration(i) * time.Second / 30
			au, err := enc.Encode(src, at, i%30 == 0)
			if err != nil {
				t.Fatal(err)
			}
			began := time.Now()
			p, err := dec.Decode(au, at)
			if err != nil {
				t.Fatal(err)
			}
			longest = max(longest, time.Since(began))
			if p != nil {
				got, last = got+1, p
			}
		}
		enc.Close()
		dec.Close()
		if last == nil || last.W != w || last.H != h {
			t.Fatalf("%dx%d: no picture of that size: %+v", w, h, got)
		}
		t.Logf("%dx%d: %d of 60 pictures, slowest %v, stride %d, chroma at %d", w, h, got, longest, last.Stride, last.UV)
		if got < 58 {
			t.Errorf("%dx%d: the decoder holds pictures back", w, h)
		}
		bottom := last.Pix[(h-2)*last.Stride:]
		if !lumaNear(last.Pix[w/4], 60, 6) || !lumaNear(bottom[w*3/4], 180, 6) || !lumaNear(last.Pix[last.UV+w/4&^1], 110, 6) || !lumaNear(last.Pix[last.UV+w/4&^1+1], 170, 6) {
			t.Errorf("%dx%d: wrong picture", w, h)
		}
	}
}

const webcamPage = `<!doctype html><script>
const tell = (o) => fetch('/result', {method: 'POST', body: JSON.stringify(o)});
(async () => {
  try {
    (await navigator.mediaDevices.getUserMedia({video: true}).catch(() => null))?.getTracks().forEach((t) => t.stop());
    const all = (await navigator.mediaDevices.enumerateDevices()).filter((d) => d.kind === 'videoinput');
    const cam = all.find((d) => d.label.startsWith('OBS Virtual Camera'));
    if (!cam) return tell({error: 'not listed: ' + all.map((d) => d.label).join(', ')});
    const s = await navigator.mediaDevices.getUserMedia({video: {deviceId: {exact: cam.deviceId}, width: 1280, height: 720}});
    const v = document.createElement('video'); v.muted = true; v.srcObject = s; await v.play();
    await new Promise((r) => setTimeout(r, 2500));
    const c = document.createElement('canvas'); c.width = v.videoWidth; c.height = v.videoHeight;
    const g = c.getContext('2d'); g.drawImage(v, 0, 0);
    const at = (x, y) => [...g.getImageData(c.width * x | 0, c.height * y | 0, 1, 1).data].slice(0, 3);
    tell({label: cam.label, w: c.width, h: c.height, left: at(.25, .5), right: at(.75, .5), frames: v.getVideoPlaybackQuality().totalVideoFrames});
  } catch (e) { tell({error: String(e)}); }
})();
</script>`

func TestProbeWebcam(t *testing.T) {
	if os.Getenv("ORBIT_PROBE") != "webcam" {
		t.Skip("ORBIT_PROBE=webcam")
	}
	if !WebcamReady() {
		t.Fatal("the virtual camera isn't installed")
	}
	out, err := OpenWebcam(1280, 720, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(time.Second / 30)
		defer tick.Stop()
		pic := bars(1280, 720)
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				out.Write(pic)
			}
		}
	}()
	defer func() { close(stop); <-stopped }()

	result := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			select {
			case result <- string(b):
			default:
			}
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, webcamPage)
	}))
	defer srv.Close()
	edge := filepath.Join(os.Getenv("ProgramFiles(x86)"), `Microsoft\Edge\Application\msedge.exe`)
	cmd := exec.Command(edge, "--headless=new", "--no-first-run", "--use-fake-ui-for-media-stream", "--user-data-dir="+t.TempDir(), srv.URL)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		exec.Command("taskkill", "/T", "/F", "/PID", itoa(cmd.Process.Pid)).Run()
		cmd.Wait()
		time.Sleep(time.Second)
	}()
	select {
	case got := <-result:
		t.Log(got)
		var r struct {
			Error       string
			W, H        int
			Left, Right [3]int
			Frames      int
		}
		if err := json.Unmarshal([]byte(got), &r); err != nil || r.Error != "" {
			t.Fatal("the browser didn't show it")
		}
		if r.Right[1]-r.Left[1] < 80 || r.Left[0] <= r.Left[2] {
			t.Error("the browser shows another picture")
		}
	case <-time.After(40 * time.Second):
		t.Fatal("no answer from the browser")
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestProbeCamera(t *testing.T) {
	if os.Getenv("ORBIT_PROBE") != "camera" {
		t.Skip("ORBIT_PROBE=camera")
	}
	list, err := Cameras()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("cameras: %+v", list)
	began := time.Now()
	c, err := OpenCamera("", 1280, 720, 30)
	if err != nil {
		t.Fatal(err)
	}
	w, h, fps := c.Size()
	t.Logf("%s: %dx%d@%d, open after %v", c.Name(), w, h, fps, time.Since(began).Round(time.Millisecond))
	n, sum := 0, 0
	for began = time.Now(); time.Since(began) < 3*time.Second; n++ {
		p, err := c.Next()
		if err != nil {
			t.Fatal(err)
		}
		if n == 45 { // only how bright it is: no picture is kept
			for y := range p.H {
				for _, v := range p.Pix[y*p.Stride:][:p.W] {
					sum += int(v)
				}
			}
			sum /= p.W * p.H
		}
	}
	t.Logf("%d pictures in 3 s, mean brightness %d", n, sum)
	c.Close()
	if n < 30 {
		t.Error("too few pictures")
	}
}

// What the first camera offers and how bright its pictures are meant to be, without starting it (its light stays off).
func TestProbeCameraFormat(t *testing.T) {
	if os.Getenv("ORBIT_PROBE") != "format" {
		t.Skip("ORBIT_PROBE=format")
	}
	leave, err := mfThread()
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	c := &mfCamera{}
	source, act, err := c.open("")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { comCall(source, mfSlotSourceShutdown); release(source); release(act) }()
	reader, err := mfCameraReader(source)
	if err != nil {
		t.Fatal(err)
	}
	defer release(reader)
	pic, x, y, err := c.format(reader, 1280, 720, 30)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %dx%d stride %d at %d,%d, %d fps, full range %v", c.name, pic.W, pic.H, pic.Stride, x, y, c.fps, fullRange(reader))
	for i := range 8 {
		var mt unsafe.Pointer
		if int32(comCall(reader, mfSlotGetNativeType, mfReaderFirstVideo, uintptr(i), uintptr(unsafe.Pointer(&mt)))) < 0 {
			break
		}
		w, h := mfGetPair(mt, &mfMTFrameSize)
		r, ok := mfGetU32(mt, &mfMTNominalRange)
		t.Logf("native %d: %dx%d %v range %d %v", i, w, h, mfGetGUID(mt, &mfMTSubtype), r, ok)
		release(mt)
	}
}
