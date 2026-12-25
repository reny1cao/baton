package client

import (
	"encoding/xml"
	"net/url"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	. "github.com/reny1cao/baton/internal/wire"
)

// Notifications of Windows, with a place to answer. The list of what stands where in
// these objects is from the metadata of Windows itself (Windows.UI.winmd).

const (
	toastClass = "5D0B6C1E-3F0A-4B5B-9C36-8E1C7C0F2A74" // what Windows calls when one is clicked
	toastGroup = "talks"
	toastKey   = `Software\Classes\AppUserModelId\` + BundleID
	toastStart = `Software\Classes\CLSID\{` + toastClass + `}`
)

// toastText is a notification as Windows wants it described:
// https://learn.microsoft.com/windows/apps/design/shell/tiles-and-notifications/toast-schema
func (d *deskApp) toastText(r DeskRing) string {
	safe := func(s string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	does := func(what, x string) string {
		return safe(url.Values{"id": {r.ID}, "talk": {r.Talk}, "do": {what}, "x": {x}}.Encode())
	}
	s := `<toast launch="` + does("open", "") + `"><visual><binding template="ToastGeneric"><text hint-maxLines="1">` + safe(r.Title) + `</text><text>` + safe(Cut(r.Body, 300)) + `</text></binding></visual>`
	if r.Talk != "" && !strings.HasPrefix(r.ID, "not-") {
		s += `<actions><input id="x" type="text" placeHolderContent="` + safe(d.say("Message", "发消息")) + `"/>`
		for _, x := range r.Options[:min(4, len(r.Options))] { // five buttons are the most there can be
			s += `<action content="` + safe(x) + `" arguments="` + does("pick", x) + `"/>`
		}
		s += `<action content="` + safe(d.say("Send", "发送")) + `" arguments="` + does("reply", "") + `" hint-inputId="x"/></actions>`
	}
	return s + `</toast>`
}

// registerToasts tells Windows who Baton is, and whom to call when a notification is clicked:
// this program, and when it does not run, a new one.
func (d *desk) registerToasts() error {
	for _, x := range [][3]string{
		{toastKey, "DisplayName", "Baton"},
		{toastKey, "IconUri", iconPath()},
		{toastKey, "CustomActivator", "{" + toastClass + "}"},
		{toastStart + `\LocalServer32`, "", `"` + appPath() + `"`},
	} {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, x[0], registry.SET_VALUE)
		if err != nil {
			return err
		}
		err = k.SetStringValue(x[1], x[2])
		_ = k.Close()
		if err != nil {
			return err
		}
	}
	type object struct{ does *[5]uintptr }
	click := &object{&[5]uintptr{same1(iUnknown, "53E31837-6600-4A81-9395-75CFFE746F94"), same0, same0,
		syscall.NewCallback(func(_ uintptr, _, args *uint16, data *struct{ key, value *uint16 }, n uint32) uintptr {
			q, _ := url.ParseQuery(windows.UTF16PtrToString(args))
			typed := ""
			for _, x := range unsafe.Slice(data, n) {
				if windows.UTF16PtrToString(x.key) == "x" && x.value != nil {
					typed = windows.UTF16PtrToString(x.value)
				}
			}
			r := DeskRing{ID: q.Get("id"), Talk: q.Get("talk")}
			switch q.Get("do") {
			case "reply":
				go d.answer(r, typed, false)
			case "pick":
				go d.answer(r, q.Get("x"), true)
			default:
				d.onMain(func() { d.show(talkPath(r.Talk)) })
			}
			return 0
		})}}
	maker := &object{&[5]uintptr{same1(iUnknown, "00000001-0000-0000-C000-000000000046"), same0, same0,
		syscall.NewCallback(func(_, _ uintptr, id *windows.GUID, out **object) uintptr {
			if *id != guid(iUnknown) && *id != guid("53E31837-6600-4A81-9395-75CFFE746F94") {
				*out = nil
				return noInterface
			}
			*out = click
			return 0
		}),
		syscall.NewCallback(func(uintptr, uintptr) uintptr { return 0 })}}
	d.kept = append(d.kept, click, maker)
	id, cookie := guid(toastClass), uint32(0)
	code, _, _ := combase.NewProc("CoRegisterClassObject").Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(maker)), 4, 1, uintptr(unsafe.Pointer(&cookie)))
	return failed(code)
}

func (d *desk) toast(r DeskRing) error {
	name, free := hstring("Windows.Data.Xml.Dom.XmlDocument")
	defer free()
	var any *com
	if code, _, _ := combase.NewProc("RoActivateInstance").Call(name, uintptr(unsafe.Pointer(&any))); failed(code) != nil {
		return failed(code)
	}
	defer any.release()
	io, err := any.as("6CD0E74E-EE65-4489-9EBF-CA43E87BA637")
	if err != nil {
		return err
	}
	defer io.release()
	text, free := hstring(d.toastText(r))
	defer free()
	if err := io.call(6, text); err != nil {
		return err
	}
	doc, err := any.as("F7F3A506-1E87-42D6-BCFB-B8C809FA5494")
	if err != nil {
		return err
	}
	defer doc.release()
	make, err := factory("Windows.UI.Notifications.ToastNotification", "04124B20-82C6-4229-B109-FD9ED4662B53")
	if err != nil {
		return err
	}
	defer make.release()
	var toast *com
	if err := make.call(6, uintptr(unsafe.Pointer(doc)), uintptr(unsafe.Pointer(&toast))); err != nil {
		return err
	}
	defer toast.release()
	if named, err := toast.as("9DFB9FD1-143A-490E-90BF-B9FBA7132DE7"); err == nil {
		id, free := hstring(r.ID)
		group, free2 := hstring(toastGroup)
		_, _ = named.call(6, id), named.call(8, group)
		free()
		free2()
		named.release()
	}
	all, err := factory("Windows.UI.Notifications.ToastNotificationManager", "50AC103F-D235-4598-BBEF-98FE4D1A3AD4")
	if err != nil {
		return err
	}
	defer all.release()
	app, free := hstring(BundleID)
	defer free()
	var by *com
	if err := all.call(7, app, uintptr(unsafe.Pointer(&by))); err != nil {
		return err
	}
	defer by.release()
	return by.call(6, uintptr(unsafe.Pointer(toast)))
}

// tidy takes away the notifications about what was seen, here or on the phone.
func (d *desk) tidy(yes func(id string) bool) error {
	all, err := factory("Windows.UI.Notifications.ToastNotificationManager", "7AB93C52-0E48-4750-BA9D-1A4113981847")
	if err != nil {
		return err
	}
	defer all.release()
	var history, list *com
	if err := all.call(6, uintptr(unsafe.Pointer(&history))); err != nil {
		return err
	}
	defer history.release()
	more, err := history.as("3BC3D253-2F31-4092-9129-8AD5ABF067DA")
	if err != nil {
		return err
	}
	defer more.release()
	app, free := hstring(BundleID)
	defer free()
	if err := more.call(7, app, uintptr(unsafe.Pointer(&list))); err != nil {
		return err
	}
	defer list.release()
	n := uint32(0)
	_ = list.call(7, uintptr(unsafe.Pointer(&n)))
	group, free := hstring(toastGroup)
	defer free()
	for i := range n {
		var toast *com
		if list.call(6, uintptr(i), uintptr(unsafe.Pointer(&toast))) != nil {
			continue
		}
		named, err := toast.as("9DFB9FD1-143A-490E-90BF-B9FBA7132DE7")
		toast.release()
		if err != nil {
			continue
		}
		var tag uintptr
		_ = named.call(7, uintptr(unsafe.Pointer(&tag)))
		named.release()
		size := uint32(0)
		p, _, _ := combase.NewProc("WindowsGetStringRawBuffer").Call(tag, uintptr(unsafe.Pointer(&size)))
		if id := windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&p))); !yes(id) {
			_ = history.call(8, tag, group, app)
		}
		_, _, _ = combase.NewProc("WindowsDeleteString").Call(tag)
	}
	return nil
}

func forgetToasts() {
	for _, k := range []string{toastKey, toastStart + `\LocalServer32`, toastStart} {
		_ = registry.DeleteKey(registry.CURRENT_USER, k)
	}
}
