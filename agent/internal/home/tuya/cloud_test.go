// SPDX-License-Identifier: GPL-3.0-or-later

package tuya

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCloudSignAndDevices(t *testing.T) {
	const id, secret = "testid", "testsecret" // forge:allow-secret (made-up)
	c := &Cloud{ID: id, Secret: secret, HTTP: http.DefaultClient}
	tokens := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("access_token")
		path := r.URL.Path
		if r.URL.RawQuery != "" {
			path = signedPath(r.URL.Path, r.URL.Query())
		}
		var body []byte
		if r.Body != nil {
			buf := new(strings.Builder)
			b := make([]byte, 1024)
			n, _ := r.Body.Read(b)
			buf.Write(b[:n])
			body = []byte(buf.String())
		}
		if r.Header.Get("sign") != c.sign(tok, r.Header.Get("t"), "", r.Method, path, body) || r.Header.Get("client_id") != id {
			json.NewEncoder(w).Encode(map[string]any{"success": false, "code": 1004, "msg": "sign invalid"})
			return
		}
		switch {
		case r.URL.Path == "/v1.0/token":
			tokens++
			json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"access_token": "tok1", "expire_time": 7200}})
		case tok != "tok1":
			json.NewEncoder(w).Encode(map[string]any{"success": false, "code": 1010, "msg": "token invalid"})
		case r.URL.Path == "/v1.0/iot-01/associated-users/devices" && r.URL.Query().Get("last_row_key") == "":
			json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"has_more": true, "last_row_key": "k1",
				"devices": []map[string]any{{"id": "d1", "name": "Lamp", "category": "dj", "local_key": "0123456789abcdef", "online": true}}}})
		case r.URL.Path == "/v1.0/iot-01/associated-users/devices":
			json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"has_more": false,
				"devices": []map[string]any{{"id": "d2", "name": "Door", "category": "mcs", "sub": true}}}})
		case strings.HasSuffix(r.URL.Path, "/model"):
			model := `{"services":[{"properties":[{"abilityId":22,"code":"bright_value_v2","accessMode":"rw","typeSpec":{"type":"value","min":10,"max":1000}},{"abilityId":20,"code":"switch_led","accessMode":"rw","typeSpec":{"type":"bool"}}]}]}`
			json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{"model": model}})
		case strings.HasSuffix(r.URL.Path, "/status"):
			json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []map[string]any{{"code": "doorcontact_state", "value": true}}})
		case strings.HasSuffix(r.URL.Path, "/shadow/properties/issue") && string(body) == `{"properties":"{\"temp_value\":700}"}`:
			json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{}})
		case strings.HasSuffix(r.URL.Path, "/commands") && strings.Contains(string(body), `"code":"switch_led"`):
			json.NewEncoder(w).Encode(map[string]any{"success": true, "result": true})
		default:
			json.NewEncoder(w).Encode(map[string]any{"success": false, "code": 2001, "msg": "unknown " + r.URL.Path})
		}
	}))
	defer srv.Close()
	c.Base = srv.URL
	ctx := context.Background()
	devs, err := c.Devices(ctx)
	if err != nil || len(devs) != 2 || devs[0].LocalKey != "0123456789abcdef" || !devs[1].Sub {
		t.Fatalf("devices %+v %v", devs, err)
	}
	dps, err := c.Model(ctx, "d1")
	if err != nil || len(dps) != 2 || dps[0].ID != 20 || dps[1].Max == nil || *dps[1].Max != 1000 {
		t.Fatalf("model %+v %v", dps, err)
	}
	st, err := c.CloudStatus(ctx, "d2")
	if err != nil || st["doorcontact_state"] != true {
		t.Fatalf("status %+v %v", st, err)
	}
	if err := c.CloudSet(ctx, "d1", map[string]any{"switch_led": true}); err != nil {
		t.Fatal(err)
	}
	if err := c.ThingSet(ctx, "d1", map[string]any{"temp_value": 700}); err != nil {
		t.Fatal(err)
	}
	if tokens != 1 {
		t.Errorf("tokens asked %d times", tokens)
	}
	bad := &Cloud{ID: id, Secret: "wrong", Base: srv.URL, HTTP: http.DefaultClient}
	if err := bad.Check(ctx); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("wrong secret: %v", err)
	}
}

func TestParseBroadcast(t *testing.T) {
	js := []byte(`{"ip":"192.168.1.20","gwId":"bf123","active":2,"encrypt":true,"productKey":"pk","version":"3.3"}`)
	rc := uint32(0)
	enc := Frame{Seq: 0, Cmd: 0x13, RetCode: &rc, Payload: ECBEncrypt(udpKey, js)}.EncodeCRC()
	if f, ok := ParseBroadcast(enc); !ok || f.ID != "bf123" || f.IP != "192.168.1.20" || f.Version != "3.3" {
		t.Errorf("6667: %+v %v", f, ok)
	}
	plain := Frame{Cmd: 0x13, RetCode: &rc, Payload: js}.EncodeCRC()
	if f, ok := ParseBroadcast(plain); !ok || f.ID != "bf123" {
		t.Errorf("6666: %+v %v", f, ok)
	}
	g, _ := Frame{Cmd: 0x13, RetCode: &rc, Payload: js}.EncodeGCM(udpKey, nil)
	if f, ok := ParseBroadcast(g); !ok || f.ID != "bf123" {
		t.Errorf("7000: %+v %v", f, ok)
	}
	if _, ok := ParseBroadcast([]byte("hello")); ok {
		t.Error("junk parsed")
	}
}
