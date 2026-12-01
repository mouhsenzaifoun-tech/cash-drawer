// Cash Drawer Opener: a small Win32 window that sends the drawer "kick"
// command to a receipt printer. Standard library only.
package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	winspool = syscall.NewLazyDLL("winspool.drv")

	registerClass = user32.NewProc("RegisterClassExW")
	createWindow  = user32.NewProc("CreateWindowExW")
	defWindowProc = user32.NewProc("DefWindowProcW")
	getMessage    = user32.NewProc("GetMessageW")
	isDialogMsg   = user32.NewProc("IsDialogMessageW")
	translateMsg  = user32.NewProc("TranslateMessage")
	dispatchMsg   = user32.NewProc("DispatchMessageW")
	postQuit      = user32.NewProc("PostQuitMessage")
	sendMessage   = user32.NewProc("SendMessageW")
	setText       = user32.NewProc("SetWindowTextW")
	setFocus      = user32.NewProc("SetFocus")
	loadCursor    = user32.NewProc("LoadCursorW")
	loadIcon      = user32.NewProc("LoadIconW")
	adjustRect    = user32.NewProc("AdjustWindowRect")
	setDPIAware   = user32.NewProc("SetProcessDPIAware")
	getDC         = user32.NewProc("GetDC")
	releaseDC     = user32.NewProc("ReleaseDC")
	getMetrics    = user32.NewProc("GetSystemMetrics")
	messageBox    = user32.NewProc("MessageBoxW")

	getDeviceCaps = gdi32.NewProc("GetDeviceCaps")
	createFont    = gdi32.NewProc("CreateFontW")

	getModuleHandle = kernel32.NewProc("GetModuleHandleW")
	createActCtx    = kernel32.NewProc("CreateActCtxW")
	activateActCtx  = kernel32.NewProc("ActivateActCtx")

	enumPrinters      = winspool.NewProc("EnumPrintersW")
	getDefaultPrinter = winspool.NewProc("GetDefaultPrinterW")
	openPrinter       = winspool.NewProc("OpenPrinterW")
	closePrinter      = winspool.NewProc("ClosePrinter")
	startDoc          = winspool.NewProc("StartDocPrinterW")
	endDoc            = winspool.NewProc("EndDocPrinter")
	startPage         = winspool.NewProc("StartPagePrinter")
	endPage           = winspool.NewProc("EndPagePrinter")
	writePrinter      = winspool.NewProc("WritePrinter")
)

type wndClassEx struct {
	size, style                        uint32
	wndProc                            uintptr
	clsExtra, wndExtra                 int32
	instance, icon, cursor, background uintptr
	menuName, className                *uint16
	iconSm                             uintptr
}

type msg struct {
	hwnd           uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

type rect struct{ left, top, right, bottom int32 }

type printerInfo4 struct {
	name, server *uint16
	attributes   uint32
}

type docInfo1 struct{ docName, outputFile, dataType *uint16 }

type actCtx struct {
	size         uint32
	flags        uint32
	source       *uint16
	arch, lang   uint16
	assemblyDir  *uint16
	resourceName *uint16
	appName      *uint16
	module       uintptr
}

const (
	idOpen    = 1 // IDOK, so the Enter key presses the button
	idRefresh = 100

	cbAddString    = 0x143
	cbGetCurSel    = 0x147
	cbResetContent = 0x14B
	cbSetCurSel    = 0x14E
)

// Drawer commands, in the same order as the list in the window.
var commands = []struct {
	label string
	bytes []byte
}{
	{"ESC/POS, pin 2 (most printers)", []byte{0x1B, 0x70, 0x00, 0x19, 0xFA}},
	{"ESC/POS, pin 5", []byte{0x1B, 0x70, 0x01, 0x19, 0xFA}},
	{"Star printers (BEL)", []byte{0x07}},
}

var (
	printers                          []string
	printerBox, commandBox, status    uintptr
	openButton, font, instance, main_ uintptr
	scale                             = 96
)

func u(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func text(p *uint16) string {
	if p == nil {
		return ""
	}
	var s []uint16
	for ; *p != 0; p = (*uint16)(unsafe.Add(unsafe.Pointer(p), 2)) {
		s = append(s, *p)
	}
	return syscall.UTF16ToString(s)
}

func px(n int) uintptr { return uintptr(n * scale / 96) }

func settingsFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "CashDrawer", "settings.txt")
}

func saveSettings(printer string, cmd int) {
	f := settingsFile()
	if f == "" {
		return
	}
	os.MkdirAll(filepath.Dir(f), 0o755)
	os.WriteFile(f, []byte(printer+"\n"+string(rune('0'+cmd))), 0o644)
}

func loadSettings() (printer string, cmd int) {
	b, err := os.ReadFile(settingsFile())
	if err != nil {
		return "", 0
	}
	parts := strings.Split(string(b), "\n")
	if len(parts) == 2 && len(parts[1]) == 1 {
		if n := int(parts[1][0] - '0'); n >= 0 && n < len(commands) {
			cmd = n
		}
	}
	return parts[0], cmd
}

func listPrinters() []string {
	const localAndNetwork = 2 | 4
	var needed, count uint32
	enumPrinters.Call(localAndNetwork, 0, 4, 0, 0, uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&count)))
	if needed == 0 {
		return nil
	}
	buf := make([]uint64, needed/8+1) // 8-byte aligned
	ok, _, _ := enumPrinters.Call(localAndNetwork, 0, 4, uintptr(unsafe.Pointer(&buf[0])), uintptr(needed),
		uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&count)))
	if ok == 0 || count == 0 {
		return nil
	}
	var names []string
	for _, p := range unsafe.Slice((*printerInfo4)(unsafe.Pointer(&buf[0])), count) {
		names = append(names, text(p.name))
	}
	return names
}

func defaultPrinter() string {
	var buf [512]uint16
	n := uint32(len(buf))
	ok, _, _ := getDefaultPrinter.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	if ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}

// sendRaw sends bytes straight to the printer, bypassing the driver's rendering.
func sendRaw(printer string, data []byte) error {
	var h uintptr
	if ok, _, err := openPrinter.Call(uintptr(unsafe.Pointer(u(printer))), uintptr(unsafe.Pointer(&h)), 0); ok == 0 {
		return err
	}
	defer closePrinter.Call(h)
	doc := docInfo1{docName: u("Open cash drawer"), dataType: u("RAW")}
	if job, _, err := startDoc.Call(h, 1, uintptr(unsafe.Pointer(&doc))); job == 0 {
		return err
	}
	defer endDoc.Call(h)
	if ok, _, err := startPage.Call(h); ok == 0 {
		return err
	}
	defer endPage.Call(h)
	var written uint32
	ok, _, err := writePrinter.Call(h, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&written)))
	if ok == 0 {
		return err
	}
	if int(written) != len(data) {
		return syscall.EIO
	}
	return nil
}

func show(s string) { setText.Call(status, uintptr(unsafe.Pointer(u(s)))) }

func add(box uintptr, s string) {
	sendMessage.Call(box, cbAddString, 0, uintptr(unsafe.Pointer(u(s))))
}

func selected(box uintptr) int {
	r, _, _ := sendMessage.Call(box, cbGetCurSel, 0, 0)
	return int(int32(r))
}

func refresh() {
	saved, _ := loadSettings()
	if i := selected(printerBox); i >= 0 && i < len(printers) {
		saved = printers[i]
	}
	printers = listPrinters()
	sendMessage.Call(printerBox, cbResetContent, 0, 0)
	choice, def := -1, defaultPrinter()
	for i, name := range printers {
		add(printerBox, name)
		if name == def {
			choice = i
		}
	}
	for i, name := range printers { // the saved printer wins over the default
		if name == saved {
			choice = i
		}
	}
	if len(printers) == 0 {
		show("No printer found. Install the printer, then press Refresh.")
		return
	}
	if choice < 0 {
		choice = 0
	}
	sendMessage.Call(printerBox, cbSetCurSel, uintptr(choice), 0)
	show("Ready.")
}

func openDrawer() {
	p, c := selected(printerBox), selected(commandBox)
	if p < 0 || p >= len(printers) || c < 0 || c >= len(commands) {
		show("Choose a printer first.")
		return
	}
	if err := sendRaw(printers[p], commands[c].bytes); err != nil {
		show("Error: " + err.Error())
		return
	}
	saveSettings(printers[p], c)
	show("Command sent to the printer.")
}

func control(class, label string, style, x, y, w, h, id int) uintptr {
	const childVisible = 0x40000000 | 0x10000000
	c, _, _ := createWindow.Call(0, uintptr(unsafe.Pointer(u(class))), uintptr(unsafe.Pointer(u(label))),
		uintptr(childVisible|style), px(x), px(y), px(w), px(h), main_, uintptr(id), instance, 0)
	sendMessage.Call(c, 0x30 /* WM_SETFONT */, font, 1)
	return c
}

func wndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	switch message {
	case 0x0002: // WM_DESTROY
		postQuit.Call(0)
		return 0
	case 0x0111: // WM_COMMAND
		if wParam>>16 == 0 { // button click
			switch wParam & 0xFFFF {
			case idOpen:
				openDrawer()
			case idRefresh:
				refresh()
			}
		}
		return 0
	}
	r, _, _ := defWindowProc.Call(hwnd, message, wParam, lParam)
	return r
}

// enableModernStyle turns on the current Windows look for buttons and lists.
func enableModernStyle() {
	const manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
<dependency><dependentAssembly><assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/></dependentAssembly></dependency>
</assembly>`
	f, err := os.CreateTemp("", "cashdrawer-*.manifest")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	f.WriteString(manifest)
	f.Close()
	ctx := actCtx{source: u(f.Name())}
	ctx.size = uint32(unsafe.Sizeof(ctx))
	h, _, _ := createActCtx.Call(uintptr(unsafe.Pointer(&ctx)))
	if h == ^uintptr(0) {
		return
	}
	var cookie uintptr
	activateActCtx.Call(h, uintptr(unsafe.Pointer(&cookie)))
}

func main() {
	runtime.LockOSThread()
	enableModernStyle()
	syscall.NewLazyDLL("comctl32.dll").NewProc("InitCommonControls").Call()
	setDPIAware.Call()
	dc, _, _ := getDC.Call(0)
	if d, _, _ := getDeviceCaps.Call(dc, 88 /* LOGPIXELSX */); d != 0 {
		scale = int(d)
	}
	releaseDC.Call(0, dc)

	instance, _, _ = getModuleHandle.Call(0)
	cursor, _, _ := loadCursor.Call(0, 32512)
	icon, _, _ := loadIcon.Call(0, 32512)
	class := u("CashDrawerWindow")
	wc := wndClassEx{wndProc: syscall.NewCallback(wndProc), instance: instance, cursor: cursor,
		icon: icon, iconSm: icon, background: 16 /* COLOR_BTNFACE+1 */, className: class}
	wc.size = uint32(unsafe.Sizeof(wc))
	if a, _, err := registerClass.Call(uintptr(unsafe.Pointer(&wc))); a == 0 {
		messageBox.Call(0, uintptr(unsafe.Pointer(u(err.Error()))), uintptr(unsafe.Pointer(u("Cash Drawer"))), 0x10)
		return
	}

	// Fixed-size window with minimize and close buttons, centred on screen.
	const style = 0x00C00000 | 0x00080000 | 0x00020000
	r := rect{0, 0, int32(px(340)), int32(px(240))}
	adjustRect.Call(uintptr(unsafe.Pointer(&r)), style, 0)
	w, h := int(r.right-r.left), int(r.bottom-r.top)
	sw, _, _ := getMetrics.Call(0)
	sh, _, _ := getMetrics.Call(1)
	main_, _, _ = createWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(u("Cash Drawer"))),
		style, uintptr((int(sw)-w)/2), uintptr((int(sh)-h)/2), uintptr(w), uintptr(h), 0, 0, instance, 0)

	height := -int32(px(15))
	font, _, _ = createFont.Call(uintptr(height), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(u("Segoe UI"))))

	const tab, dropList, vscroll, defButton = 0x00010000, 0x0003, 0x00200000, 0x0001
	control("STATIC", "Printer:", 0, 16, 12, 200, 20, 0)
	printerBox = control("COMBOBOX", "", tab|dropList|vscroll, 16, 34, 222, 220, 101)
	control("BUTTON", "Refresh", tab, 246, 33, 78, 28, idRefresh)
	control("STATIC", "Drawer command:", 0, 16, 72, 200, 20, 0)
	commandBox = control("COMBOBOX", "", tab|dropList, 16, 94, 308, 160, 102)
	openButton = control("BUTTON", "OPEN DRAWER", tab|defButton, 16, 136, 308, 52, idOpen)
	status = control("STATIC", "", 0, 16, 198, 308, 38, 0)

	for _, c := range commands {
		add(commandBox, c.label)
	}
	_, cmd := loadSettings()
	sendMessage.Call(commandBox, cbSetCurSel, uintptr(cmd), 0)
	refresh()

	user32.NewProc("ShowWindow").Call(main_, 1)
	setFocus.Call(openButton)

	var m msg
	for {
		got, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(got) <= 0 {
			break
		}
		if handled, _, _ := isDialogMsg.Call(main_, uintptr(unsafe.Pointer(&m))); handled == 0 {
			translateMsg.Call(uintptr(unsafe.Pointer(&m)))
			dispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}
