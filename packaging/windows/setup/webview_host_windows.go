//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"sync"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

const (
	wmDestroy    = 0x0002
	wmMove       = 0x0003
	wmSize       = 0x0005
	wmActivate   = 0x0006
	wmClose      = 0x0010
	wmNCLBtnDown = 0x00A1
	wmMoving     = 0x0216
	wmApp        = 0x8000
	wmQuit       = 0x0012
	waInactive   = 0
	gaRoot       = 2
	imageIcon    = 1
	lrDefaultSz  = 0x0040
	lrShared     = 0x8000
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type winPoint struct {
	X int32
	Y int32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

var (
	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procLoadImageW            = user32.NewProc("LoadImageW")
	procLoadCursorW           = user32.NewProc("LoadCursorW")
	procSetFocus              = user32.NewProc("SetFocus")
	procGetMessageW           = user32.NewProc("GetMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procDispatchMessageW      = user32.NewProc("DispatchMessageW")
	procPostQuitMessage       = user32.NewProc("PostQuitMessage")
	procPostMessageW          = user32.NewProc("PostMessageW")
	procGetAncestor           = user32.NewProc("GetAncestor")
	procIsDialogMessageW      = user32.NewProc("IsDialogMessageW")
)

var (
	hostRegistryMu sync.RWMutex
	hostRegistry   = map[uintptr]*framelessHost{}
	registerOnce   sync.Once
	hostClassName  *uint16
)

type hostRPCMessage struct {
	ID     int               `json:"id"`
	Method string            `json:"method"`
	Params []json.RawMessage `json:"params"`
}

type framelessHost struct {
	hwnd      uintptr
	chromium  *edge.Chromium
	mu        sync.Mutex
	bindings  map[string]any
	dispatchQ []func()
	shown     bool
	onReady   func()
}

func getHost(hwnd uintptr) *framelessHost {
	hostRegistryMu.RLock()
	h := hostRegistry[hwnd]
	hostRegistryMu.RUnlock()
	return h
}

func setHost(hwnd uintptr, h *framelessHost) {
	hostRegistryMu.Lock()
	if h == nil {
		delete(hostRegistry, hwnd)
	} else {
		hostRegistry[hwnd] = h
	}
	hostRegistryMu.Unlock()
}

func hostWndProc(hwnd, msg, wp, lp uintptr) uintptr {
	h := getHost(hwnd)
	if h == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	switch msg {
	case wmApp:
		h.drainDispatch()
	case wmMove, wmMoving:
		if h.chromium != nil {
			_ = h.chromium.NotifyParentWindowPositionChanged()
		}
	case wmNCLBtnDown:
		_, _, _ = procSetFocus.Call(hwnd)
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	case wmSize:
		if h.chromium != nil {
			h.chromium.Resize()
		}
	case wmActivate:
		if wp != waInactive && h.chromium != nil {
			h.chromium.Focus()
		}
	case wmClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
	case wmDestroy:
		setHost(hwnd, nil)
		_, _, _ = procPostQuitMessage.Call(0)
	default:
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	return 0
}

func ensureHostClass(hInst windows.Handle) {
	registerOnce.Do(func() {
		hostClassName, _ = windows.UTF16PtrFromString("RetrorbSetupHost")
		icon, _, _ := procLoadImageW.Call(uintptr(hInst), 1, imageIcon, 0, 0, lrDefaultSz|lrShared)
		cursor, _, _ := procLoadCursorW.Call(0, 32512)
		brush, _, _ := procCreateSolidBrush.Call(darkCanvasCOLORREF)
		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			HInstance:     hInst,
			LpszClassName: hostClassName,
			HIcon:         windows.Handle(icon),
			HIconSm:       windows.Handle(icon),
			HCursor:       windows.Handle(cursor),
			HbrBackground: brush,
			LpfnWndProc:   windows.NewCallback(hostWndProc),
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
}

func newFramelessHost(title string, width, height int, dataPath string) (*framelessHost, error) {
	_, _, _ = procCoInitializeEx.Call(0, coinitApartment)

	var hInst windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &hInst); err != nil {
		return nil, err
	}
	ensureHostClass(hInst)

	var work winRect
	x := int32(120)
	y := int32(100)
	if ret, _, _ := procSystemParametersW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&work)), 0); ret != 0 {
		workW := int(work.Right - work.Left)
		workH := int(work.Bottom - work.Top)
		x = work.Left + int32((workW-width)/2)
		y = work.Top + int32((workH-height)/2)
	}

	titlePtr, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return nil, err
	}

	chromium := edge.NewChromium()
	chromium.DataPath = dataPath
	chromium.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateAllow)

	h := &framelessHost{
		chromium: chromium,
		bindings: make(map[string]any),
	}
	chromium.MessageCallback = h.onMessage
	chromium.NavigationCompletedCallback = func(_ *edge.ICoreWebView2, _ *edge.ICoreWebView2NavigationCompletedEventArgs) {
		if h.onReady != nil {
			h.onReady()
		}
	}

	style := uintptr(wsPopup | wsMinimizeBox | wsSysMenu | wsClipChildren)
	hwnd, _, createErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(hostClassName)),
		uintptr(unsafe.Pointer(titlePtr)),
		style,
		uintptr(x),
		uintptr(y),
		uintptr(width),
		uintptr(height),
		0,
		0,
		uintptr(hInst),
		0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowExW falhou: %v", createErr)
	}
	h.hwnd = hwnd
	setHost(hwnd, h)

	dark := uint32(1)
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmDarkMode, uintptr(unsafe.Pointer(&dark)), unsafe.Sizeof(dark))
	corner := uint32(dwmRoundCorners)
	_, _, _ = procDwmSetWindowAttr.Call(hwnd, dwmCornerPreference, uintptr(unsafe.Pointer(&corner)), unsafe.Sizeof(corner))
	margins := dwmMargins{Left: 1, Right: 1, Top: 1, Bottom: 1}
	_, _, _ = procDwmExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&margins)))

	if !chromium.Embed(hwnd) {
		_, _, _ = procDestroyWindow.Call(hwnd)
		return nil, errors.New("falha ao inicializar WebView2")
	}

	if ctrl := chromium.GetController(); ctrl != nil {
		if c2 := ctrl.GetICoreWebView2Controller2(); c2 != nil {
			_ = c2.PutDefaultBackgroundColor(edge.COREWEBVIEW2_COLOR{A: 255, R: 0x1B, G: 0x1C, B: 0x1E})
		}
	}
	if settings, err := chromium.GetSettings(); err == nil && settings != nil {
		_ = settings.PutAreDefaultContextMenusEnabled(false)
		_ = settings.PutAreDevToolsEnabled(false)
	}
	chromium.Resize()
	_ = chromium.Show()
	return h, nil
}

func (h *framelessHost) drainDispatch() {
	h.mu.Lock()
	if len(h.dispatchQ) == 0 {
		h.mu.Unlock()
		return
	}
	q := append([]func(){}, h.dispatchQ...)
	h.dispatchQ = nil
	h.mu.Unlock()
	for _, fn := range q {
		fn()
	}
}

func (h *framelessHost) Window() uintptr {
	return h.hwnd
}

func (h *framelessHost) Show() {
	if h.hwnd == 0 || h.shown {
		return
	}
	h.shown = true
	_, _, _ = procShowWindow.Call(h.hwnd, swShow)
	_, _, _ = procSetForegroundWindow.Call(h.hwnd)
	if h.chromium != nil {
		h.chromium.Resize()
		_ = h.chromium.Show()
		h.chromium.Focus()
	}
}

func (h *framelessHost) Navigate(url string) {
	if h.chromium != nil {
		h.chromium.Navigate(url)
	}
}

func (h *framelessHost) Eval(js string) {
	if h.chromium != nil {
		h.chromium.Eval(js)
	}
}

func (h *framelessHost) Dispatch(fn func()) {
	h.mu.Lock()
	h.dispatchQ = append(h.dispatchQ, fn)
	h.mu.Unlock()
	if h.hwnd != 0 {
		_, _, _ = procPostMessageW.Call(h.hwnd, wmApp, 0, 0)
	}
}

func (h *framelessHost) Terminate() {
	_, _, _ = procPostQuitMessage.Call(0)
}

func (h *framelessHost) Destroy() {
	if h.hwnd != 0 {
		_, _, _ = procPostMessageW.Call(h.hwnd, wmClose, 0, 0)
	}
}

func (h *framelessHost) Run() {
	h.drainDispatch()
	var msg winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}
		if msg.Message == wmQuit {
			return
		}
		root, _, _ := procGetAncestor.Call(msg.Hwnd, gaRoot)
		dlgRet, _, _ := procIsDialogMessageW.Call(root, uintptr(unsafe.Pointer(&msg)))
		if dlgRet != 0 {
			continue
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func (h *framelessHost) Bind(name string, fn any) error {
	v := reflect.ValueOf(fn)
	if v.Kind() != reflect.Func {
		return errors.New("only functions can be bound")
	}
	if n := v.Type().NumOut(); n > 2 {
		return errors.New("function may only return a value or a value+error")
	}
	h.mu.Lock()
	h.bindings[name] = fn
	h.mu.Unlock()

	nameJSON, _ := json.Marshal(name)
	h.chromium.Init("(function() { var name = " + string(nameJSON) + ";" + `
		var RPC = window._rpc = (window._rpc || {nextSeq: 1});
		window[name] = function() {
		  var seq = RPC.nextSeq++;
		  var promise = new Promise(function(resolve, reject) {
			RPC[seq] = {
			  resolve: resolve,
			  reject: reject,
			};
		  });
		  window.external.invoke(JSON.stringify({
			id: seq,
			method: name,
			params: Array.prototype.slice.call(arguments),
		  }));
		  return promise;
		}
	})()`)
	return nil
}

func (h *framelessHost) onMessage(msg string) {
	var d hostRPCMessage
	if err := json.Unmarshal([]byte(msg), &d); err != nil {
		return
	}
	id := strconv.Itoa(d.ID)
	if res, err := h.callBinding(d); err != nil {
		errJSON, _ := json.Marshal(err.Error())
		h.Dispatch(func() {
			h.Eval("window._rpc[" + id + "].reject(" + string(errJSON) + "); window._rpc[" + id + "] = undefined")
		})
	} else if b, err := json.Marshal(res); err != nil {
		errJSON, _ := json.Marshal(err.Error())
		h.Dispatch(func() {
			h.Eval("window._rpc[" + id + "].reject(" + string(errJSON) + "); window._rpc[" + id + "] = undefined")
		})
	} else {
		h.Dispatch(func() {
			h.Eval("window._rpc[" + id + "].resolve(" + string(b) + "); window._rpc[" + id + "] = undefined")
		})
	}
}

func (h *framelessHost) callBinding(d hostRPCMessage) (any, error) {
	h.mu.Lock()
	fn, ok := h.bindings[d.Method]
	h.mu.Unlock()
	if !ok {
		return nil, nil
	}
	v := reflect.ValueOf(fn)
	isVariadic := v.Type().IsVariadic()
	numIn := v.Type().NumIn()
	if (isVariadic && len(d.Params) < numIn-1) || (!isVariadic && len(d.Params) != numIn) {
		return nil, errors.New("function arguments mismatch")
	}
	args := make([]reflect.Value, 0, len(d.Params))
	for i := range d.Params {
		var arg reflect.Value
		if isVariadic && i >= numIn-1 {
			arg = reflect.New(v.Type().In(numIn - 1).Elem())
		} else {
			arg = reflect.New(v.Type().In(i))
		}
		if err := json.Unmarshal(d.Params[i], arg.Interface()); err != nil {
			return nil, err
		}
		args = append(args, arg.Elem())
	}

	errorType := reflect.TypeOf((*error)(nil)).Elem()
	res := v.Call(args)
	switch len(res) {
	case 0:
		return nil, nil
	case 1:
		if res[0].Type().Implements(errorType) {
			if res[0].Interface() != nil {
				return nil, res[0].Interface().(error)
			}
			return nil, nil
		}
		return res[0].Interface(), nil
	case 2:
		if !res[1].Type().Implements(errorType) {
			return nil, errors.New("second return value must be an error")
		}
		if res[1].Interface() == nil {
			return res[0].Interface(), nil
		}
		return res[0].Interface(), res[1].Interface().(error)
	default:
		return nil, errors.New("unexpected number of return values")
	}
}
