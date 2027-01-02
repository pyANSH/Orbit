// SPDX-License-Identifier: GPL-3.0-or-later

package main

// The tools of `Orbit mcp` for how this PC and the user's other devices look in their device lists (PROTOCOL 69, 69.1):
// device_look reads it, set_device_look changes it. The picture comes from a file on this PC; Orbit never fetches one
// from the internet.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"unicode"

	"orbit/internal/model"
)

func init() {
	mcpTools = append(mcpTools, mcpLookTools...)
	mcpNoteHandlers["device_look"] = (*mcpServer).deviceLook
	mcpNoteHandlers["set_device_look"] = (*mcpServer).setDeviceLook
}

// maxLookFile is what Orbit takes (PROTOCOL 69).
const maxLookFile = 12 << 20

const lookDeviceArg = "A device that isn't a PC, by its name or id in Orbithread's device list: headphones, a mouse, a phone. Leave it out for this PC."

var mcpLookTools = []map[string]any{
	{"name": "device_look", "description": "How a device is shown in the user's device lists: whether it has a picture of its own or a drawing, and " +
		"which. For this PC also its maker and model, form (laptop, tower, …) and finish; its drawing has the PC's wallpaper on the screen. " +
		"With device: an accessory, a phone or a tablet.",
		"inputSchema": schema(map[string]any{"device": str(lookDeviceArg)}), "annotations": map[string]any{"readOnlyHint": true}},
	{"name": "set_device_look", "description": "Change how a device is shown on this PC and the user's other devices. Use it when the user asks for a " +
		"better picture of a device, or when its drawing is wrong. To set a picture: 1. read what the device is with device_look, and ask the " +
		"user for the model or colour if the name doesn't say; 2. find or make a picture of that exact model in that exact colour, seen from " +
		"the front or from the top, the whole device in view, nothing else in it, on a transparent background (PNG); 3. save it to a file on " +
		"this PC and look at it yourself; 4. call this with the file's path. Orbithread takes no web address. PNG or JPEG, at most 12 MB and " +
		"40 megapixels (a progressive JPEG: 10); it is shown at most 1600 pixels long. Changes only what you pass.",
		"inputSchema": schema(map[string]any{
			"device":           str(lookDeviceArg),
			"wallpaper_path":   str("A PNG or JPEG on this PC for a phone or tablet drawing. Its real wallpaper stays the same."),
			"remove_wallpaper": map[string]any{"type": "boolean", "description": "Clear the wallpaper on a phone or tablet drawing."},
			"picture_path":     str("The full path of a PNG or JPEG file on this PC. Not in a hidden folder."),
			"remove_picture":   map[string]any{"type": "boolean", "description": "true: go back to the drawing."},
			"form": map[string]any{"type": "string", "enum": slices.Concat([]string{"auto"}, model.LookForms, model.AccessoryForms),
				"description": "What is drawn while there is no picture. auto: what fits best. This PC: " + strings.Join(model.LookForms, ", ") +
					" (tower is a computer beside its screen, mini a small box beside its screen, server has no screen). An accessory: " +
					strings.Join(model.AccessoryForms, ", ") + ". Phones and tablets have none."},
			"finish": map[string]any{"type": "string", "enum": append([]string{"auto"}, model.LookFinishes...), "description": "The colour of this PC's drawing. auto: as the PC finds it. Not with device."},
		})},
}

// lookDevice is a device of Orbithread's list (GET /api/x/v1/look/devices).
type lookDevice struct {
	ID   string      `json:"id"`
	Name string      `json:"name"`
	Kind string      `json:"kind"`
	PC   bool        `json:"pc"`
	Self bool        `json:"self"`
	Look *model.Look `json:"look"`
}

// lookDevice finds the device want (a name or an id); nil = this PC.
func (s *mcpServer) lookDevice(ctx context.Context, tool, want string) (*lookDevice, error) {
	if want = strings.TrimSpace(want); want == "" {
		return nil, nil
	}
	b, err := s.lookReq(ctx, tool, http.MethodGet, "/devices", nil)
	if err != nil {
		return nil, err
	}
	var r struct {
		Devices []lookDevice `json:"devices"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	d, err := pickLookDevice(r.Devices, want)
	switch {
	case err != nil:
		return nil, err
	case d.Self:
		return nil, nil
	case d.PC:
		return nil, fmt.Errorf("%s is another PC. How it looks is set on that PC: in Orbithread's settings there, or by an agent running there.", d.Name)
	}
	return &d, nil
}

// pickLookDevice is the one of devs called want: its id, else its name, else the only one whose name contains it.
func pickLookDevice(devs []lookDevice, want string) (lookDevice, error) {
	key := lookKey(want)
	var same, close []lookDevice
	for _, d := range devs {
		name := lookKey(d.Name)
		switch {
		case d.ID == want:
			return d, nil
		case name == key:
			same = append(same, d)
		case key != "" && name != "" && (strings.Contains(name, key) || strings.Contains(key, name) || sharesWord(d.Name, want)):
			close = append(close, d)
		}
	}
	whole := slices.DeleteFunc(slices.Clone(close), func(d lookDevice) bool { return !strings.Contains(lookKey(d.Name), key) })
	list := func(devs []lookDevice) string {
		var out []string
		for _, d := range devs {
			out = append(out, fmt.Sprintf("%q (%s, id %s)", d.Name, d.Kind, d.ID))
		}
		return strings.Join(out, ", ")
	}
	switch {
	case len(same) == 1:
		return same[0], nil
	case len(same) > 1:
		return lookDevice{}, fmt.Errorf("%d devices are called %q: %s. Pass the id of the one you mean.", len(same), want, list(same))
	case len(whole) == 1:
		return whole[0], nil
	case len(whole) > 1:
		return lookDevice{}, fmt.Errorf("%q fits more than one device: %s. Pass the full name or the id.", want, list(whole))
	case len(close) > 0:
		return lookDevice{}, fmt.Errorf("no device is called %q. Close names: %s.", want, list(close))
	case len(devs) == 0:
		return lookDevice{}, errors.New("Orbithread's device list is empty")
	}
	return lookDevice{}, fmt.Errorf("no device is called %q. The devices are: %s.", want, list(devs))
}

// lookKey is a name for comparing: small letters and digits only, so "AirPods Max" is "airpods-max".
func lookKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// sharesWord: a and b have a word of three letters or more in common.
func sharesWord(a, b string) bool {
	words := func(s string) []string {
		return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	}
	in := words(b)
	return slices.ContainsFunc(words(a), func(w string) bool { return len(w) > 2 && slices.Contains(in, w) })
}

// lookCall makes a request about the look (body: JSON, or the picture) and returns the look it answers with.
func (s *mcpServer) lookCall(ctx context.Context, tool, method, path string, body []byte) (l model.Look, err error) {
	b, err := s.lookReq(ctx, tool, method, path, body)
	if err != nil {
		return l, err
	}
	return l, json.Unmarshal(b, &l)
}

func (s *mcpServer) lookReq(ctx context.Context, tool, method, path string, body []byte) ([]byte, error) {
	var send func() (io.Reader, error)
	if body != nil {
		send = func() (io.Reader, error) { return bytes.NewReader(body), nil }
	}
	st, b, err := s.orbit.apiReq(ctx, tool, method, "/api/x/v1/look"+path, send, nil, nil)
	switch {
	case err != nil:
		return nil, err
	case st == http.StatusNotFound && strings.Contains(string(b), "in its list"): // the device went meanwhile
		return nil, errors.New(apiError(b))
	case st == http.StatusNotFound:
		return nil, errors.New("This Orbithread is too old for this. Update Orbithread.")
	case st == http.StatusBadRequest || st == http.StatusRequestEntityTooLarge || st == http.StatusTooManyRequests:
		return nil, errors.New(apiError(b))
	case st != http.StatusOK:
		return nil, refusal(st, b)
	}
	return b, nil
}

func lookLine(l model.Look) string {
	name := strings.TrimSpace(l.Maker + " " + l.Model)
	if l.Model == "" {
		name = strings.TrimSpace(l.Maker + " computer, model unknown")
	}
	shown := "a drawing"
	if l.Picture != "" {
		shown = "its own picture"
	}
	out := fmt.Sprintf("This PC: %s. Form: %s. Finish: %s. Shown as %s", name, l.Form, cmpOr(l.Finish, "unknown"), shown)
	if l.Picture == "" && l.Wallpaper != "" {
		out += " with its wallpaper on the screen"
	}
	return out + "."
}

// line says how d looks.
func (d lookDevice) line() string {
	var l model.Look
	if d.Look != nil {
		l = *d.Look
	}
	shown := "the drawing that fits its name and kind"
	switch {
	case l.Picture != "":
		shown = "its own picture"
	case l.Form != "":
		shown = "a drawing of the form " + l.Form
	case !model.AccessoryID(d.ID):
		shown = "the usual drawing of its kind"
	}
	if l.Wallpaper != "" {
		shown += ". The drawing has a wallpaper"
	}
	return fmt.Sprintf("%s (%s, id %s). Shown as %s.", d.Name, d.Kind, d.ID, shown)
}

func (s *mcpServer) deviceLook(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Device string `json:"device"`
	}
	if len(raw) > 0 {
		if err := args(raw, &a); err != nil {
			return "", err
		}
	}
	if d, err := s.lookDevice(ctx, "device_look", a.Device); err != nil {
		return "", err
	} else if d != nil {
		return d.line(), nil
	}
	l, err := s.lookCall(ctx, "device_look", http.MethodGet, "", nil)
	if err != nil {
		return "", err
	}
	return lookLine(l), nil
}

func (s *mcpServer) setDeviceLook(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Device          string `json:"device"`
		WallpaperPath   string `json:"wallpaper_path"`
		RemoveWallpaper bool   `json:"remove_wallpaper"`
		PicturePath     string `json:"picture_path"`
		RemovePicture   bool   `json:"remove_picture"`
		Form            string `json:"form"`
		Finish          string `json:"finish"`
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	a.PicturePath = strings.TrimSpace(a.PicturePath)
	a.WallpaperPath = strings.TrimSpace(a.WallpaperPath)
	wall := a.WallpaperPath != "" || a.RemoveWallpaper
	switch {
	case a.PicturePath != "" && a.RemovePicture:
		return "", errors.New("give picture_path or remove_picture, not both")
	case a.WallpaperPath != "" && a.RemoveWallpaper:
		return "", errors.New("give wallpaper_path or remove_wallpaper, not both")
	case !wall && a.PicturePath == "" && !a.RemovePicture && a.Form == "" && a.Finish == "":
		return "", errors.New("give picture_path, remove_picture, wallpaper_path, remove_wallpaper, form or finish")
	}
	var picture []byte
	if a.PicturePath != "" { // read first: with a wrong path nothing changes
		path, err := s.orbit.sourcePath(a.PicturePath)
		if err != nil {
			return "", err
		}
		if picture, err = readLookFile(path); err != nil {
			return "", err
		}
	}
	d, err := s.lookDevice(ctx, "set_device_look", a.Device)
	path, forms := "", model.LookForms
	switch {
	case err != nil:
		return "", err
	case d != nil:
		path, forms = "/device/"+url.PathEscape(d.ID), nil
		if model.AccessoryID(d.ID) {
			forms = model.AccessoryForms
		}
		if a.Finish != "" {
			return "", errors.New("finish is for this PC only, not with device")
		}
	}
	if wall && (d == nil || model.AccessoryID(d.ID) || d.Kind != "phone" && d.Kind != "tablet") {
		return "", errors.New("choose a phone or tablet for a wallpaper")
	}
	var wallpaper []byte
	if a.WallpaperPath != "" {
		source, err := s.orbit.sourcePath(a.WallpaperPath)
		if err != nil {
			return "", err
		}
		wallpaper, err = readLookFile(source)
		if err != nil {
			return "", err
		}
	}
	if a.Form != "" && a.Form != "auto" && !slices.Contains(forms, a.Form) {
		if len(forms) == 0 {
			return "", fmt.Errorf("%s has no drawing to choose. Set a picture instead.", d.Name)
		}
		return "", fmt.Errorf("form must be auto or one of %s here", strings.Join(forms, ", "))
	}
	var l model.Look
	if a.Form != "" || a.Finish != "" {
		change := map[string]string{}
		for k, v := range map[string]string{"form": a.Form, "finish": a.Finish} {
			if v == "auto" {
				change[k] = ""
			} else if v != "" {
				change[k] = v
			}
		}
		b, _ := json.Marshal(change)
		if l, err = s.lookCall(ctx, "set_device_look", http.MethodPut, path, b); err != nil {
			return "", err
		}
	}
	if picture != nil {
		l, err = s.lookCall(ctx, "set_device_look", http.MethodPut, path+"/picture", picture)
	} else if a.RemovePicture {
		l, err = s.lookCall(ctx, "set_device_look", http.MethodDelete, path+"/picture", nil)
	}
	if err != nil {
		return "", err
	}
	if wall {
		method := http.MethodPut
		if a.RemoveWallpaper {
			method = http.MethodDelete
		}
		l, err = s.lookCall(ctx, "set_device_look", method, path+"/wallpaper", wallpaper)
		if err != nil {
			return "", err
		}
	}
	if d != nil {
		d.Look = &l
		return "Changed. " + d.line(), nil
	}
	return "Changed. " + lookLine(l), nil
}

// readLookFile reads a picture of at most maxLookFile.
func readLookFile(path string) ([]byte, error) {
	fi, err := os.Stat(path)
	switch {
	case err != nil:
		return nil, fmt.Errorf("can't read %s: %v", path, err)
	case !fi.Mode().IsRegular():
		return nil, fmt.Errorf("%s isn't a file", path)
	case fi.Size() > maxLookFile:
		return nil, errors.New("the picture is over 12 MB; make it smaller first")
	}
	return os.ReadFile(path)
}
