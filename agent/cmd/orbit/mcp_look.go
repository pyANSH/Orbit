// SPDX-License-Identifier: GPL-3.0-or-later

package main

// The tools of `Orbit mcp` for how this PC looks on the user's other devices (PROTOCOL 69): device_look reads it,
// set_device_look changes it. The picture comes from a file on this PC; Orbit never fetches one from the internet.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"orbit/internal/model"
)

func init() {
	mcpTools = append(mcpTools, mcpLookTools...)
	mcpNoteHandlers["device_look"] = (*mcpServer).deviceLook
	mcpNoteHandlers["set_device_look"] = (*mcpServer).setDeviceLook
}

// maxLookFile is what Orbit takes (PROTOCOL 69).
const maxLookFile = 12 << 20

var mcpLookTools = []map[string]any{
	{"name": "device_look", "description": "How this PC is shown in the device list on the user's other devices: its maker and model, its form " +
		"(laptop, tower, …) and finish, and whether it has a picture of its own. Without a picture it is a drawing of the form, with the " +
		"PC's wallpaper on the screen.",
		"inputSchema": schema(map[string]any{}), "annotations": map[string]any{"readOnlyHint": true}},
	{"name": "set_device_look", "description": "Change how this PC is shown on the user's other devices. Use it when the user asks for a " +
		"better picture of this PC, or when its form is wrong. To set a picture: 1. read the maker and model with device_look; 2. find or " +
		"make a picture of that exact machine, seen from the front, the whole machine in view, nothing else in it, on a transparent " +
		"background (PNG); 3. save it to a file on this PC and look at it yourself; 4. call this with the file's path. Orbithread takes " +
		"no web address. PNG or JPEG, at most 12 MB and 40 megapixels (a progressive JPEG: 10); it is shown at most 1600 pixels long. Changes only what you pass.",
		"inputSchema": schema(map[string]any{
			"picture_path":   str("The full path of a PNG or JPEG file on this PC. Not in a hidden folder."),
			"remove_picture": map[string]any{"type": "boolean", "description": "true: go back to the drawing."},
			"form": map[string]any{"type": "string", "enum": append([]string{"auto"}, model.LookForms...),
				"description": "What is drawn: tower is a computer beside its screen, mini a small box beside its screen, server has no screen. auto: as the PC finds it."},
			"finish": map[string]any{"type": "string", "enum": append([]string{"auto"}, model.LookFinishes...), "description": "The drawing's colour. auto: as the PC finds it."},
		})},
}

// lookCall makes a request about the look (body: JSON, or the picture) and returns the look it answers with.
func (s *mcpServer) lookCall(ctx context.Context, tool, method, path string, body []byte) (l model.Look, err error) {
	var send func() (io.Reader, error)
	if body != nil {
		send = func() (io.Reader, error) { return bytes.NewReader(body), nil }
	}
	st, b, err := s.orbit.apiReq(ctx, tool, method, "/api/x/v1/look"+path, send, nil, nil)
	switch {
	case err != nil:
		return l, err
	case st == http.StatusNotFound:
		return l, errors.New("This Orbithread is too old for this. Update Orbithread.")
	case st == http.StatusBadRequest || st == http.StatusRequestEntityTooLarge || st == http.StatusTooManyRequests:
		return l, errors.New(apiError(b))
	case st != http.StatusOK:
		return l, refusal(st, b)
	}
	return l, json.Unmarshal(b, &l)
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

func (s *mcpServer) deviceLook(ctx context.Context, _ json.RawMessage) (string, error) {
	l, err := s.lookCall(ctx, "device_look", http.MethodGet, "", nil)
	if err != nil {
		return "", err
	}
	return lookLine(l), nil
}

func (s *mcpServer) setDeviceLook(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		PicturePath   string `json:"picture_path"`
		RemovePicture bool   `json:"remove_picture"`
		Form          string `json:"form"`
		Finish        string `json:"finish"`
	}
	if err := args(raw, &a); err != nil {
		return "", err
	}
	a.PicturePath = strings.TrimSpace(a.PicturePath)
	switch {
	case a.PicturePath != "" && a.RemovePicture:
		return "", errors.New("give picture_path or remove_picture, not both")
	case a.PicturePath == "" && !a.RemovePicture && a.Form == "" && a.Finish == "":
		return "", errors.New("give picture_path, remove_picture, form or finish")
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
	var l model.Look
	var err error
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
		if l, err = s.lookCall(ctx, "set_device_look", http.MethodPut, "", b); err != nil {
			return "", err
		}
	}
	if picture != nil {
		l, err = s.lookCall(ctx, "set_device_look", http.MethodPut, "/picture", picture)
	} else if a.RemovePicture {
		l, err = s.lookCall(ctx, "set_device_look", http.MethodDelete, "/picture", nil)
	}
	if err != nil {
		return "", err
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
