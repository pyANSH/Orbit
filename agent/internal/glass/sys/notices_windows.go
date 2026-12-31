// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"sync"
	"time"
	"unsafe"
)

// Windows' notification centre through UserNotificationListener (Windows.UI.Notifications.Management). Its own change
// event needs an app package, which a downloaded Orbithread has not; watch_windows.go hears of changes in other ways.

var (
	iidIUserNotificationListenerStatics = guid("FF6123CF-4386-4AA3-B73D-B804E5B63B23")

	noticeMu sync.Mutex // one listing at a time. Nothing else waits for it: it takes Windows seconds
)

const (
	slotListenerCurrent = 6 // statics

	slotListenerAsk    = 6
	slotListenerStatus = 7
	slotListenerList   = 10
	slotListenerClear  = 12
	slotListenerRemove = 13

	slotNoticeNotification = 6 // IUserNotification
	slotNoticeApp          = 7
	slotNoticeID           = 8
	slotNoticeTime         = 9
	slotNotificationVisual = 8 // INotification
	slotVisualBindings     = 8 // INotificationVisual
	slotVisualBinding      = 9
	slotBindingTexts       = 11 // INotificationBinding
	slotTextText           = 6  // IAdaptiveNotificationText
	slotAppID              = 7  // IAppInfo
	slotAppDisplay         = 8
	slotDisplayName        = 6 // IAppDisplayInfo

	slotResults = 8 // IAsyncOperation

	kindToast   = 1
	mostNotices = 200 // at most; Windows keeps fewer
	readTexts   = 8
)

const listLimit = 20 * time.Second

// left is a listing that was still under way when the shell was switched off. Cancelled, it leaks
// some handles each time. So it is kept, with the apartment it runs in, and the next listing puts it away. There is
// never more than one.
var left leftover

type leftover struct {
	op   unsafe.Pointer
	free func()
}

func (l *leftover) keep(op unsafe.Pointer) {
	l.op = op
	l.free, _ = holdMTA()
}

func (l *leftover) drop() {
	release(l.op)
	l.free()
	*l = leftover{}
}

func accessName(status int32) string {
	switch status {
	case 1:
		return "allowed"
	case 2:
		return "denied"
	}
	return "unknown"
}

func withListener(f func(l unsafe.Pointer) error) error {
	st, err := factory("Windows.UI.Notifications.Management.UserNotificationListener", &iidIUserNotificationListenerStatics)
	if err != nil {
		return err
	}
	defer release(st)
	l := object(st, slotListenerCurrent)
	if l == nil {
		return errNoAnswer
	}
	defer release(l)
	return f(l)
}

func listenerStatus() string {
	s := "unknown"
	_ = withListener(func(l unsafe.Pointer) error {
		s = accessName(number(l, slotListenerStatus))
		return nil
	})
	return s
}

// requestAccess starts Windows' question to the user. A var so that a test needs none.
var requestAccess = func() (op unsafe.Pointer, err error) {
	err = withListener(func(l unsafe.Pointer) error {
		if err := check("RequestAccessAsync", call(l, slotListenerAsk, uintptr(unsafe.Pointer(&op)))); err != nil {
			return err
		}
		if op == nil {
			return errNoAnswer
		}
		return nil
	})
	return op, err
}

const askLimit = 2 * time.Minute // the user reads a question

// askListener waits for the user's answer. Meanwhile the notifications are read, and the shell may be switched off.
func askListener(halt <-chan struct{}) (string, error) {
	const what = "RequestAccessAsync"
	op, err := requestAccess()
	if err != nil {
		return "unknown", err
	}
	err = await(what, op, askLimit, halt)
	if err == ErrStopped { // the question stays on the screen, and so does what it runs in
		free, _ := holdMTA()
		go func() {
			defer free()
			defer release(op)
			_ = await(what, op, askLimit, nil)
		}()
		return "unknown", err
	}
	defer release(op)
	if err != nil {
		return "unknown", err
	}
	return accessName(number(op, slotResults)), nil
}

// listNotices reads them all. It takes seconds when there are many: Windows writes to its database for each one.
func listNotices(halt <-chan struct{}) (out []note, status string, err error) {
	noticeMu.Lock()
	defer noticeMu.Unlock()
	status = "unknown"
	err = withListener(func(l unsafe.Pointer) error {
		if status = accessName(number(l, slotListenerStatus)); status != "allowed" {
			return nil
		}
		if left.op != nil { // from a shell that was switched off meanwhile
			if err := await("GetNotificationsAsync", left.op, listLimit, halt); err == ErrStopped {
				return err
			}
			left.drop()
		}
		var op unsafe.Pointer
		if err := check("GetNotificationsAsync", call(l, slotListenerList, kindToast, uintptr(unsafe.Pointer(&op)))); err != nil {
			return err
		}
		if op == nil {
			return errNoAnswer
		}
		if err := await("GetNotificationsAsync", op, listLimit, halt); err != nil {
			if err == ErrStopped {
				left.keep(op)
			} else {
				release(op)
			}
			return err
		}
		defer release(op)
		list := object(op, slotResults)
		if list == nil {
			return errNoAnswer
		}
		defer release(list)
		each(list, mostNotices, func(n unsafe.Pointer) { out = append(out, readNotice(n)) })
		return nil
	})
	return out, status, err
}

func readNotice(n unsafe.Pointer) note {
	x := note{id: uint32(number(n, slotNoticeID))}
	var ticks int64 // 100 ns since 1601
	call(n, slotNoticeTime, uintptr(unsafe.Pointer(&ticks)))
	x.at = time.Unix(0, (ticks-116444736000000000)*100)
	if app := object(n, slotNoticeApp); app != nil {
		x.app = text(app, slotAppID)
		if d := object(app, slotAppDisplay); d != nil {
			x.appName = text(d, slotDisplayName)
			release(d)
		}
		release(app)
	}
	body := object(n, slotNoticeNotification)
	if body == nil {
		return x
	}
	defer release(body)
	visual := object(body, slotNotificationVisual)
	if visual == nil {
		return x
	}
	defer release(visual)
	b := toastBinding(visual)
	if b == nil {
		return x
	}
	defer release(b)
	if texts := object(b, slotBindingTexts); texts != nil {
		each(texts, readTexts, func(t unsafe.Pointer) {
			if s := text(t, slotTextText); s != "" {
				x.texts = append(x.texts, s)
			}
		})
		release(texts)
	}
	return x
}

// toastBinding is the toast's layout: today's generic one, else the first of an old template.
func toastBinding(visual unsafe.Pointer) unsafe.Pointer {
	var b unsafe.Pointer
	if h, err := newHString("ToastGeneric"); err == nil {
		call(visual, slotVisualBinding, uintptr(h), uintptr(unsafe.Pointer(&b)))
		h.free()
	}
	if b != nil {
		return b
	}
	if all := object(visual, slotVisualBindings); all != nil {
		call(all, 6, 0, uintptr(unsafe.Pointer(&b)))
		release(all)
	}
	return b
}

func dropNotice(id uint32) error {
	return withListener(func(l unsafe.Pointer) error {
		return check("RemoveNotification", call(l, slotListenerRemove, uintptr(id)))
	})
}

func dropNotices() error {
	return withListener(func(l unsafe.Pointer) error {
		return check("ClearNotifications", call(l, slotListenerClear))
	})
}
