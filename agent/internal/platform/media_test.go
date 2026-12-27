// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
)

func TestArtDataURI(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1280, 720)) // a 16:9 video thumbnail full of noise (hard to compress)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range src.Pix {
		src.Pix[i] = uint8(r.IntN(256))
	}
	var raw bytes.Buffer
	png.Encode(&raw, src)
	uri, err := ArtDataURI(raw.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	b64, ok := strings.CutPrefix(uri, "data:image/jpeg;base64,")
	if !ok || len(uri) > ArtBytes {
		t.Fatalf("uri %.40s… (%d bytes)", uri, len(uri))
	}
	data, _ := base64.StdEncoding.DecodeString(b64)
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != ArtSize || img.Bounds().Dy() != ArtSize {
		t.Fatalf("decoded %v %v", img.Bounds(), err)
	}
	var big MediaInfo
	big.setArt(raw.Bytes())
	if img, err := jpeg.Decode(bytes.NewReader(big.Cover)); err != nil || big.Art != uri || img.Bounds().Dx() != CoverSize || img.Bounds().Dy() != CoverSize || len(big.Cover) > CoverBytes {
		t.Fatalf("cover: %v, %d bytes", err, len(big.Cover))
	}
	small := image.NewRGBA(image.Rect(0, 0, 40, 30)) // small art stays small, cropped square
	raw.Reset()
	png.Encode(&raw, small)
	uri, _ = ArtDataURI(raw.Bytes())
	data, _ = base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, "data:image/jpeg;base64,"))
	if img, err := jpeg.Decode(bytes.NewReader(data)); err != nil || img.Bounds().Dx() != 30 || img.Bounds().Dy() != 30 {
		t.Fatalf("small art: %v", err)
	}
	if _, err := ArtDataURI([]byte("not an image")); err == nil {
		t.Fatal("garbage accepted")
	}
	if a := DemoArt(color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}); !strings.HasPrefix(a, "data:image/jpeg;base64,") {
		t.Fatalf("demo art %.30s", a)
	}
}

func TestAppFromAUMID(t *testing.T) {
	for in, want := range map[string]string{
		"Spotify.exe": "Spotify", "spotify": "Spotify", "Chrome": "Chrome", "MSEdge": "Edge", "308046B0AF4A39CB": "Firefox",
		"SpotifyAB.SpotifyMusic_zpdnekdrzrea0!Spotify": "Spotify", "AppleInc.AppleMusicWin_nzyj5cx40ttqa!App": "Apple Music",
		"Contoso.CoolPlayer_abc123!App": "CoolPlayer", `C:\Program Files\VideoLAN\VLC\vlc.exe`: "VLC", "potplayer.exe": "Potplayer", "": "",
	} {
		if got := AppFromAUMID(in); got != want {
			t.Errorf("AppFromAUMID(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestArtDataURIRefusesHugeDimensions: a tiny PNG claiming 40000×40000 pixels is refused before decoding
// (image.Decode would allocate 6.4 GB for it).
func TestArtDataURIRefusesHugeDimensions(t *testing.T) {
	var raw bytes.Buffer
	png.Encode(&raw, image.NewGray(image.Rect(0, 0, 1, 1)))
	b := raw.Bytes()
	// IHDR: 8-byte signature, length, "IHDR", width, height, ...; patch the size and fix the CRC.
	binary.BigEndian.PutUint32(b[16:], 40000)
	binary.BigEndian.PutUint32(b[20:], 40000)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := ArtDataURI(b)
	runtime.ReadMemStats(&after)
	if err == nil {
		t.Fatal("huge art accepted")
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 64<<20 {
		t.Fatalf("allocated %d MB for a %d-byte PNG", grew>>20, len(b))
	}
}
