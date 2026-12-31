// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"orbit/internal/iphone"
	"orbit/internal/model"
)

type fakePhoneFiles map[string]string // path → contents; a file made later has a higher name

func (f fakePhoneFiles) List(dir string) (out []string, _ error) {
	for p := range f {
		if rest, ok := strings.CutPrefix(p, dir+"/"); ok {
			if n, _, _ := strings.Cut(rest, "/"); !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

func (f fakePhoneFiles) Infos(paths []string) ([]iphone.FileInfo, error) {
	out := make([]iphone.FileInfo, len(paths))
	for i, p := range paths {
		n := time.Duration(0)
		for _, c := range p {
			if c >= '0' && c <= '9' {
				n = n*10 + time.Duration(c-'0')
			}
		}
		out[i] = iphone.FileInfo{Size: int64(len(f[p])), Made: time.Unix(1_700_000_000, 0).Add(n * time.Microsecond)}
	}
	return out, nil
}

func (f fakePhoneFiles) Copy(w io.Writer, path string, _ int64) error {
	b, ok := f[path]
	if !ok {
		return iphone.ErrNoFile
	}
	_, err := io.WriteString(w, b)
	return err
}

func (fakePhoneFiles) Close() {}

func TestPhotoNames(t *testing.T) {
	got := photoNames([]string{"IMG_1.HEIC", "IMG_1.MOV", "IMG_1.AAE", "IMG_2.MOV", "IMG_3.JPG", "IMG_E3.JPG", "IMG_4.PNG"})
	if want := []string{"IMG_1.HEIC", "IMG_2.MOV", "IMG_3.JPG", "IMG_4.PNG"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestIPhonePhotos(t *testing.T) {
	e := newLinkEnv(t)
	open := openPhoneFiles
	defer func() { openPhoneFiles = open }()
	openPhoneFiles = func(context.Context, bool) (phoneFiles, error) { return nil, errNoPhoneLink }
	e.srv.reg.AddReport(model.Report{ID: "ph1", Name: "iPhone", Kind: "phone", OS: "ios"})
	get := func(q string) (out struct {
		Items []struct{ ID, Name string }
		Next  string
	}) {
		t.Helper()
		w := e.req("GET", "/api/devices/ph1/photos?"+q, local, "session", "")
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if w := e.req("GET", "/api/devices/ph1/photos", local, "session", ""); w.Code != 409 || !strings.Contains(w.Body.String(), "tap Trust") {
		t.Fatalf("a phone that doesn't trust this computer: %d %s", w.Code, w.Body)
	}
	openPhoneFiles = func(context.Context, bool) (phoneFiles, error) {
		return fakePhoneFiles{"/DCIM/100APPLE/IMG_0001.JPG": string(phJPEG), "/DCIM/100APPLE/IMG_0002.MOV": "film",
			"/DCIM/101APPLE/IMG_1003.PNG": string(phPNG), "/DCIM/101APPLE/IMG_1003.AAE": "x"}, nil
	}
	a := get("&limit=2")
	if len(a.Items) != 2 || a.Items[0].Name != "IMG_1003.PNG" || a.Items[1].Name != "IMG_0002.MOV" || a.Next == "" {
		t.Fatalf("first page %+v", a)
	}
	b := get("&limit=2&before=" + a.Next)
	if len(b.Items) != 1 || b.Items[0].Name != "IMG_0001.JPG" || b.Next != "" {
		t.Fatalf("second page %+v", b)
	}
	if v := get("&filter=videos"); len(v.Items) != 1 || v.Items[0].Name != "IMG_0002.MOV" {
		t.Fatalf("videos %+v", v)
	}
	if w := e.req("GET", "/api/devices/ph1/photos?before=i99", local, "session", ""); w.Code != 409 {
		t.Errorf("an unknown place in the list: %d %s", w.Code, w.Body)
	}
	e.srv.reg.AddReport(model.Report{ID: "ph2", Name: "Other iPhone", Kind: "phone", OS: "ios"})
	if w := e.req("GET", "/api/devices/ph1/photos", local, "session", ""); w.Code != 409 || !strings.Contains(w.Body.String(), "apart") {
		t.Errorf("two iPhones: %d %s", w.Code, w.Body)
	}
}
