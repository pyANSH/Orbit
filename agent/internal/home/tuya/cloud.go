// SPDX-License-Identifier: GPL-3.0-or-later

package tuya

// The Tuya IoT cloud's OpenAPI (developer.tuya.com): the user makes a cloud project once, links their Smart Life app
// account to it and pastes the project's Access ID and Access Secret into Orbit. Orbit then lists their devices with
// each one's local key (for the LAN protocol), reads the data point numbers of each device's functions (the thing
// model), and reads or sets cloud-only devices such as battery sensors.
//
// Every request is signed: sign = upper(hex(HMAC-SHA256(secret, clientId + accessToken + t + nonce + stringToSign)))
// with stringToSign = METHOD "\n" hex(SHA256(body)) "\n" "" "\n" path?sorted-query, accessToken empty when asking for
// a token. Tokens last about two hours and are asked for again when they run out.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Regions are the OpenAPI data centres, by the code Orbit stores. A cloud project lives in one of them: the one
// picked when it was made (India for Indian accounts).
var Regions = map[string]string{
	"in":   "https://openapi.tuyain.com",
	"cn":   "https://openapi.tuyacn.com",
	"us":   "https://openapi.tuyaus.com",
	"us-e": "https://openapi-ueaz.tuyaus.com",
	"eu":   "https://openapi.tuyaeu.com",
	"eu-w": "https://openapi-weaz.tuyaeu.com",
	"sg":   "https://openapi-sg.iotbing.com",
}

// Cloud is a client for one cloud project. Safe for concurrent use.
type Cloud struct {
	ID, Secret string
	Base       string // a Regions value; tests point it at their server
	HTTP       *http.Client

	mu     sync.Mutex
	token  string
	expiry time.Time
}

// NewCloud makes a client for region (a Regions key).
func NewCloud(id, secret, region string) (*Cloud, error) {
	base, ok := Regions[region]
	switch {
	case !ok:
		return nil, fmt.Errorf("unknown Tuya region %q", region)
	case strings.TrimSpace(id) == "" || strings.TrimSpace(secret) == "":
		return nil, errors.New("the Access ID and Access Secret are both needed")
	}
	return &Cloud{ID: strings.TrimSpace(id), Secret: strings.TrimSpace(secret), Base: base,
		HTTP: &http.Client{Timeout: 15 * time.Second}}, nil
}

// CloudDevice is one device as the cloud lists it.
type CloudDevice struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Product  string `json:"product_name"`
	LocalKey string `json:"local_key"`
	Online   bool   `json:"online"`
	Sub      bool   `json:"sub"` // behind a gateway (Zigbee, BLE): never on the LAN by itself
	Icon     string `json:"icon"`
}

// DP is one data point of a device's thing model: its number, code and how its value looks.
type DP struct {
	ID    int      `json:"id"`
	Code  string   `json:"code"`
	Type  string   `json:"type"` // bool | value | enum | string | bitmap | raw
	Mode  string   `json:"mode"` // rw | ro | wr
	Min   *float64 `json:"min,omitempty"`
	Max   *float64 `json:"max,omitempty"`
	Scale int      `json:"scale,omitempty"`
	Step  float64  `json:"step,omitempty"`
	Unit  string   `json:"unit,omitempty"`
	Range []string `json:"range,omitempty"` // enum values
}

// apiError is the cloud's own answer to a failed request.
type apiError struct {
	Code int
	Msg  string
}

func (e apiError) Error() string {
	switch e.Code {
	case 1004, 1010, 1011:
		return "the Tuya cloud refused the Access ID or Secret (" + e.Msg + ")"
	case 28841105, 28841002:
		return "the Tuya cloud project isn't allowed to do this: add the IoT Core API service to it (" + e.Msg + ")"
	case 1106:
		return "the Tuya cloud says this account has no permission for the device: link the Smart Life app account to the cloud project"
	}
	return fmt.Sprintf("the Tuya cloud answered %d: %s", e.Code, e.Msg)
}

// sign is the request signature (hex, upper case).
func (c *Cloud) sign(token, t, nonce, method, path string, body []byte) string {
	sum := sha256.Sum256(body)
	str := method + "\n" + hex.EncodeToString(sum[:]) + "\n\n" + path
	m := hmac.New(sha256.New, []byte(c.Secret))
	m.Write([]byte(c.ID + token + t + nonce + str))
	return strings.ToUpper(hex.EncodeToString(m.Sum(nil)))
}

// signedPath puts the query in sorted order, as the signature wants it.
func signedPath(path string, q url.Values) string {
	if len(q) == 0 {
		return path
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+q.Get(k))
	}
	return path + "?" + strings.Join(parts, "&")
}

// do sends one request and decodes "result" into out.
func (c *Cloud) do(ctx context.Context, method, path string, q url.Values, body any, out any) error {
	tok := ""
	if path != "/v1.0/token" {
		var err error
		if tok, err = c.accessToken(ctx); err != nil {
			return err
		}
	}
	err := c.raw(ctx, tok, method, path, q, body, out)
	var ae apiError
	if errors.As(err, &ae) && (ae.Code == 1010 || ae.Code == 1011) && tok != "" { // the token ran out early
		c.mu.Lock()
		c.token = ""
		c.mu.Unlock()
		if tok, err = c.accessToken(ctx); err != nil {
			return err
		}
		return c.raw(ctx, tok, method, path, q, body, out)
	}
	return err
}

func (c *Cloud) raw(ctx context.Context, tok, method, path string, q url.Values, body any, out any) error {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	sp := signedPath(path, q)
	req, err := http.NewRequestWithContext(ctx, method, c.Base+sp, bytes.NewReader(b))
	if err != nil {
		return err
	}
	t := strconv.FormatInt(time.Now().UnixMilli(), 10)
	req.Header.Set("client_id", c.ID)
	req.Header.Set("t", t)
	req.Header.Set("sign_method", "HMAC-SHA256")
	req.Header.Set("sign", c.sign(tok, t, "", method, sp, b))
	if tok != "" {
		req.Header.Set("access_token", tok)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("can't reach the Tuya cloud: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("the Tuya cloud's answer broke off: %w", err)
	}
	var env struct {
		Success bool            `json:"success"`
		Code    int             `json:"code"`
		Msg     string          `json:"msg"`
		Result  json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("the Tuya cloud answered %d with something that isn't JSON", resp.StatusCode)
	}
	if !env.Success {
		return apiError{Code: env.Code, Msg: env.Msg}
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("the Tuya cloud's answer has an unexpected shape: %w", err)
		}
	}
	return nil
}

// accessToken is a valid token, asking for a new one when the last runs out within a minute.
func (c *Cloud) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.token != "" && time.Until(c.expiry) > time.Minute {
		t := c.token
		c.mu.Unlock()
		return t, nil
	}
	c.mu.Unlock()
	var r struct {
		AccessToken string `json:"access_token"`
		ExpireTime  int    `json:"expire_time"`
		UID         string `json:"uid"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1.0/token", url.Values{"grant_type": {"1"}}, nil, &r); err != nil {
		return "", err
	}
	if r.AccessToken == "" {
		return "", errors.New("the Tuya cloud sent no token")
	}
	c.mu.Lock()
	c.token, c.expiry = r.AccessToken, time.Now().Add(time.Duration(max(r.ExpireTime, 120))*time.Second)
	c.mu.Unlock()
	return r.AccessToken, nil
}

// Check asks for a token: it tells whether the ID, Secret and region are right.
func (c *Cloud) Check(ctx context.Context) error {
	_, err := c.accessToken(ctx)
	return err
}

// Devices lists every device of the app accounts linked to the cloud project (at most 500).
func (c *Cloud) Devices(ctx context.Context) ([]CloudDevice, error) {
	var out []CloudDevice
	last := ""
	for range 25 {
		var r struct {
			Devices    []CloudDevice `json:"devices"`
			HasMore    bool          `json:"has_more"`
			LastRowKey string        `json:"last_row_key"`
		}
		q := url.Values{"size": {"20"}}
		if last != "" {
			q.Set("last_row_key", last)
		}
		if err := c.do(ctx, http.MethodGet, "/v1.0/iot-01/associated-users/devices", q, nil, &r); err != nil {
			return nil, err
		}
		out = append(out, r.Devices...)
		if !r.HasMore || r.LastRowKey == "" || r.LastRowKey == last {
			break
		}
		last = r.LastRowKey
	}
	return out, nil
}

// Model reads a device's data points (numbers, codes, types) from its thing model.
func (c *Cloud) Model(ctx context.Context, id string) ([]DP, error) {
	var r struct {
		Model string `json:"model"`
	}
	if err := c.do(ctx, http.MethodGet, "/v2.0/cloud/thing/"+url.PathEscape(id)+"/model", nil, nil, &r); err != nil {
		return nil, err
	}
	return parseModel(r.Model)
}

func parseModel(raw string) ([]DP, error) {
	var m struct {
		Services []struct {
			Properties []struct {
				AbilityID  int    `json:"abilityId"`
				Code       string `json:"code"`
				AccessMode string `json:"accessMode"`
				TypeSpec   struct {
					Type  string   `json:"type"`
					Min   *float64 `json:"min"`
					Max   *float64 `json:"max"`
					Scale int      `json:"scale"`
					Step  float64  `json:"step"`
					Unit  string   `json:"unit"`
					Range []string `json:"range"`
				} `json:"typeSpec"`
			} `json:"properties"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, errors.New("the Tuya cloud's thing model can't be read")
	}
	var out []DP
	for _, s := range m.Services {
		for _, p := range s.Properties {
			if p.AbilityID <= 0 || p.Code == "" {
				continue
			}
			ts := p.TypeSpec
			out = append(out, DP{ID: p.AbilityID, Code: p.Code, Type: ts.Type, Mode: p.AccessMode, Min: ts.Min, Max: ts.Max,
				Scale: ts.Scale, Step: ts.Step, Unit: ts.Unit, Range: ts.Range})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// CloudStatus reads a device's data points from the cloud, by code.
func (c *Cloud) CloudStatus(ctx context.Context, id string) (map[string]any, error) {
	var r []struct {
		Code  string `json:"code"`
		Value any    `json:"value"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1.0/iot-03/devices/"+url.PathEscape(id)+"/status", nil, nil, &r); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(r))
	for _, s := range r {
		out[s.Code] = s.Value
	}
	return out, nil
}

// CloudSet sends commands (code → value) to a device through the cloud.
func (c *Cloud) CloudSet(ctx context.Context, id string, values map[string]any) error {
	type cmd struct {
		Code  string `json:"code"`
		Value any    `json:"value"`
	}
	cmds := make([]cmd, 0, len(values))
	for k, v := range values {
		cmds = append(cmds, cmd{k, v})
	}
	sort.Slice(cmds, func(i, j int) bool { return cmds[i].Code < cmds[j].Code })
	return c.do(ctx, http.MethodPost, "/v1.0/iot-03/devices/"+url.PathEscape(id)+"/commands", nil,
		map[string]any{"commands": cmds}, nil)
}

// ThingSet writes data points (code → value) through the device's thing model, the codes Model returns.
func (c *Cloud) ThingSet(ctx context.Context, id string, values map[string]any) error {
	props, err := json.Marshal(values)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, "/v2.0/cloud/thing/"+url.PathEscape(id)+"/shadow/properties/issue", nil,
		map[string]any{"properties": string(props)}, nil)
}

// CloudStatuses reads up to 20 devices' data points in one request, by device id then code.
func (c *Cloud) CloudStatuses(ctx context.Context, ids []string) (map[string]map[string]any, error) {
	if len(ids) == 0 || len(ids) > 20 {
		return nil, errors.New("ask for 1 to 20 devices")
	}
	var r []struct {
		ID     string `json:"id"`
		Status []struct {
			Code  string `json:"code"`
			Value any    `json:"value"`
		} `json:"status"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1.0/iot-03/devices/status", url.Values{"device_ids": {strings.Join(ids, ",")}}, nil, &r); err != nil {
		return nil, err
	}
	out := make(map[string]map[string]any, len(r))
	for _, d := range r {
		m := make(map[string]any, len(d.Status))
		for _, s := range d.Status {
			m[s.Code] = s.Value
		}
		out[d.ID] = m
	}
	return out, nil
}
