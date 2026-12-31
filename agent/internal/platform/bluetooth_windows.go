// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/model"
)

// btRows asks SetupAPI for every present node of the Bluetooth device class whose instance id is a classic
// (BTHENUM) or BLE (BTHLE, BTHLEDEVICE) node — paired devices keep their nodes present while disconnected — and
// reads these documented device properties in-process (read-only, no admin):
//
//	{104EA319-6EE2-4701-BD47-8DDBF425BBE5} 2   DEVPKEY_Bluetooth_Battery (byte, %)
//	{83DA6326-97A6-4088-9453-A1923F573B29} 15  DEVPKEY_Device_IsConnected (bool) — on the BTHENUM\DEV_ / BTHLE\DEV_ node
//	{2BD67D8B-8BEB-48D5-87E0-6CDA3428040A} 10  Bluetooth Class of Device (uint32)
//	{2BD67D8B-8BEB-48D5-87E0-6CDA3428040A} 11  PKEY_DeviceInterface_Bluetooth_LastConnectedTime (FILETIME, propkey.h)
//	{995EF0B0-7EB3-4A8B-B9CE-068BB3F4AF69} 1   PKEY_Devices_Aep_Bluetooth_Le_Appearance (uint16, propkey.h)
//	{8C7ED206-3F8A-4827-B3AB-AE9E1FAEFC6C} 2   DEVPKEY_Device_ContainerId (GUID, devpkey.h) — ties it to its audio endpoints
//
// It returns one row per device node and per service node that has a battery, reports connected or names a
// service that hints the kind (btService). Classic headsets carry the battery on their Hands-Free service node,
// BLE devices on the BTHLE\DEV_ node; rows are joined by the MAC inside the instance id (btmerge.go).
func btRows(ctx context.Context) ([]btRow, error) {
	devs, err := windows.SetupDiGetClassDevsEx(&guidDevClassBluetooth, "", 0, windows.DIGCF_PRESENT, 0, "")
	if err != nil {
		return nil, fmt.Errorf("bluetooth: SetupDiGetClassDevs: %w", err)
	}
	defer devs.Close()
	var rows []btRow
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := devs.EnumDeviceInfo(i)
		if err != nil {
			if err == windows.ERROR_NO_MORE_ITEMS {
				break
			}
			return nil, fmt.Errorf("bluetooth: SetupDiEnumDeviceInfo: %w", err)
		}
		id, err := devs.DeviceInstanceID(data)
		if err != nil || !isBTNode(id) || btMAC(id) == "" {
			continue
		}
		r := btRow{ID: id}
		if v, ok := devPropInt(devs, data, &devpkeyBTBattery); ok {
			b := int(v)
			r.Battery = &b
		}
		if v, ok := devPropInt(devs, data, &devpkeyIsConnected); ok {
			c := v != 0
			r.Connected = &c
		}
		dev := isDevNode(id)
		if !dev && r.Battery == nil && (r.Connected == nil || !*r.Connected) && svcKind(btService(id)) == "" {
			continue
		}
		if dev {
			r.Class, _ = devPropInt(devs, data, &devpkeyBTClassOfDevice)
			r.Appearance, _ = devPropInt(devs, data, &devpkeyBTLEAppearance)
			if typ, b, ok := devProp(devs, data, &devpkeyBTLastConnected); ok && typ == windows.DEVPROP_TYPE_FILETIME && len(b) >= 8 {
				ft := windows.Filetime{LowDateTime: le32(b[0:4]), HighDateTime: le32(b[4:8])}
				if t := time.Unix(0, ft.Nanoseconds()); ft.HighDateTime != 0 && t.Year() > 2000 {
					r.LastConn = &t
				}
			}
			if typ, b, ok := devProp(devs, data, &devpkeyContainerID); ok && typ == windows.DEVPROP_TYPE_GUID && len(b) >= 16 {
				g := *(*windows.GUID)(unsafe.Pointer(&b[0]))
				r.Container = strings.ToLower(g.String())
			}
		}
		r.Name = devName(devs, data)
		rows = append(rows, r)
	}
	return rows, nil
}

func le32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}

var (
	procSetupDiGetDevicePropertyW = windows.NewLazySystemDLL("setupapi.dll").NewProc("SetupDiGetDevicePropertyW")

	guidDevClassBluetooth  = mustGUID("{E0CBF06C-CD8B-4647-BB8A-263B43F0F974}") // GUID_DEVCLASS_BLUETOOTH
	devpkeyBTBattery       = devPropKey("{104EA319-6EE2-4701-BD47-8DDBF425BBE5}", 2)
	devpkeyIsConnected     = devPropKey("{83DA6326-97A6-4088-9453-A1923F573B29}", 15)
	devpkeyBTClassOfDevice = devPropKey("{2BD67D8B-8BEB-48D5-87E0-6CDA3428040A}", 10)
	devpkeyBTLastConnected = devPropKey("{2BD67D8B-8BEB-48D5-87E0-6CDA3428040A}", 11)
	devpkeyBTLEAppearance  = devPropKey("{995EF0B0-7EB3-4A8B-B9CE-068BB3F4AF69}", 1)
	devpkeyContainerID     = devPropKey("{8C7ED206-3F8A-4827-B3AB-AE9E1FAEFC6C}", 2)
)

func devPropKey(fmtID string, pid uint32) windows.DEVPROPKEY {
	return windows.DEVPROPKEY{FmtID: windows.DEVPROPGUID(mustGUID(fmtID)), PID: windows.DEVPROPID(pid)}
}

// devProp reads a small device property (≤ 16 bytes: scalars, FILETIME, GUID); ok is false when it is absent.
func devProp(devs windows.DevInfo, data *windows.DevInfoData, key *windows.DEVPROPKEY) (windows.DEVPROPTYPE, []byte, bool) {
	var typ windows.DEVPROPTYPE
	var buf [16]byte
	var size uint32
	r, _, _ := procSetupDiGetDevicePropertyW.Call(uintptr(devs), uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(key)),
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&size)), 0)
	if r == 0 {
		return 0, nil, false
	}
	return typ, buf[:min(int(size), len(buf))], true
}

// devPropInt reads an integer or boolean device property; ok is false when it is absent, empty or not a number.
func devPropInt(devs windows.DevInfo, data *windows.DevInfoData, key *windows.DEVPROPKEY) (v int64, ok bool) {
	typ, b, ok := devProp(devs, data, key)
	if !ok {
		return 0, false
	}
	need := map[windows.DEVPROPTYPE]int{
		windows.DEVPROP_TYPE_SBYTE: 1, windows.DEVPROP_TYPE_BYTE: 1, windows.DEVPROP_TYPE_BOOLEAN: 1,
		windows.DEVPROP_TYPE_INT16: 2, windows.DEVPROP_TYPE_UINT16: 2,
		windows.DEVPROP_TYPE_INT32: 4, windows.DEVPROP_TYPE_UINT32: 4,
		windows.DEVPROP_TYPE_INT64: 8, windows.DEVPROP_TYPE_UINT64: 8,
	}[typ]
	if need == 0 || len(b) < need {
		return 0, false // DEVPROP_TYPE_EMPTY / NULL or not a scalar
	}
	var u uint64
	for i := need - 1; i >= 0; i-- { // little-endian
		u = u<<8 | uint64(b[i])
	}
	switch typ {
	case windows.DEVPROP_TYPE_SBYTE:
		return int64(int8(u)), true
	case windows.DEVPROP_TYPE_INT16:
		return int64(int16(u)), true
	case windows.DEVPROP_TYPE_INT32:
		return int64(int32(u)), true
	}
	return int64(u), true // BOOLEAN: DEVPROP_TRUE is 0xFF, DEVPROP_FALSE 0
}

// devName is the node's display name as Device Manager shows it: FriendlyName, else the device description.
func devName(devs windows.DevInfo, data *windows.DevInfoData) string {
	for _, p := range []windows.SPDRP{windows.SPDRP_FRIENDLYNAME, windows.SPDRP_DEVICEDESC} {
		if v, err := devs.DeviceRegistryProperty(data, p); err == nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	return ""
}

var btLastErr struct {
	sync.Mutex
	msg string
}

// Accessories lists every Bluetooth device paired with this PC, connected or not, with its kind, battery (while
// connected), Windows' last connected time and container id (mergeAccessories). One SetupAPI pass; the caller caches.
func Accessories(ctx context.Context) []model.Accessory {
	list, err := ListAccessories(ctx)
	btLastErr.Lock()
	if msg := errString(err); msg != btLastErr.msg && ctx.Err() == nil { // caller cancelling is not a failure
		if msg != "" {
			log.Printf("bluetooth accessories: %s", msg) // logged once per distinct failure, not every poll
		}
		btLastErr.msg = msg
	}
	btLastErr.Unlock()
	return list
}

// ListAccessories is Accessories for who has to tell "none" from "Windows didn't answer". It logs nothing.
func ListAccessories(ctx context.Context) ([]model.Accessory, error) {
	rows, err := btRows(ctx)
	if err != nil {
		return nil, err
	}
	btMemo.Lock()
	defer btMemo.Unlock()
	return mergeAccessories(rows, btMemo.m, time.Now()), nil
}

// btMemo is mergeAccessories' battery memory across scans.
var btMemo = struct {
	sync.Mutex
	m map[string]batteryMemo
}{m: map[string]batteryMemo{}}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
