package client

import (
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// What Windows and its web page window (WebView2) are asked for is behind COM: an
// object is a pointer to a list of functions, and each has a fixed place in it.

var (
	combase  = windows.NewLazySystemDLL("combase.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	shcore   = windows.NewLazySystemDLL("shcore.dll")
)

type com struct{ does *[80]uintptr }

// call uses the function at a place. The first three are the same in every object.
//
//go:uintptrescapes
func (o *com) call(at int, a ...uintptr) error {
	code, _, _ := syscall.SyscallN(o.does[at], append([]uintptr{uintptr(unsafe.Pointer(o))}, a...)...)
	return failed(code)
}

func failed(code uintptr) error {
	if int32(code) < 0 {
		return syscall.Errno(uint32(code))
	}
	return nil
}

// as is the same object with other functions, named by a GUID.
func (o *com) as(id string) (other *com, err error) {
	g := guid(id)
	err = o.call(0, uintptr(unsafe.Pointer(&g)), uintptr(unsafe.Pointer(&other)))
	return
}

func (o *com) release() {
	if o != nil {
		_ = o.call(2)
	}
}

// text is what a function that gives one back says.
func (o *com) text(at int) string {
	var p *uint16
	if o.call(at, uintptr(unsafe.Pointer(&p))) != nil || p == nil {
		return ""
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(p))
	return windows.UTF16PtrToString(p)
}

func guid(s string) windows.GUID {
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic(err)
	}
	return g
}

func wide(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil { // there is a zero in it
		p = new(uint16)
	}
	return p
}

// ---- Being called back ---------------------------------------------------------------

// handler is an object of ours with one function. Windows holds on to it, and so do we.
type handler struct {
	does *[4]uintptr
	f    func(a uintptr, b *com)
}

const iUnknown, noInterface = "00000000-0000-0000-C000-000000000046", 0x80004002

var (
	same0      = syscall.NewCallback(func(uintptr) uintptr { return 1 }) // AddRef and Release: it never goes away
	handled    = sync.OnceValue(func() *[4]uintptr { return &[4]uintptr{same1(iUnknown), same0, same0, called} })
	handlersMu sync.Mutex
	handlers   []*handler
	called     = syscall.NewCallback(func(this *handler, a uintptr, b *com) uintptr { this.f(a, b); return 0 })
)

// same1 answers which kinds an object of ours is.
func same1(ids ...string) uintptr {
	kinds := each(ids, guid)
	return syscall.NewCallback(func(this uintptr, id *windows.GUID, out *uintptr) uintptr {
		for _, k := range kinds {
			if *id == k {
				*out = this
				return 0
			}
		}
		*out = 0
		return noInterface
	})
}

func on(f func(a uintptr, b *com)) uintptr {
	h := &handler{handled(), f}
	handlersMu.Lock()
	handlers = append(handlers, h)
	handlersMu.Unlock()
	return uintptr(unsafe.Pointer(h))
}

// ---- What Windows itself has -------------------------------------------------------------

// hstring is text as the newer parts of Windows want it.
func hstring(s string) (uintptr, func()) {
	var h uintptr
	u, _ := windows.UTF16FromString(s)
	if len(u) > 1 {
		_, _, _ = combase.NewProc("WindowsCreateString").Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	}
	return h, func() { _, _, _ = combase.NewProc("WindowsDeleteString").Call(h) }
}

// factory is a part of Windows by its name.
func factory(name, id string) (o *com, err error) {
	h, free := hstring(name)
	defer free()
	g := guid(id)
	code, _, _ := combase.NewProc("RoGetActivationFactory").Call(h, uintptr(unsafe.Pointer(&g)), uintptr(unsafe.Pointer(&o)))
	return o, failed(code)
}
