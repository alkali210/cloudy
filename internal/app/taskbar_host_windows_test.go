package app

import (
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Cross-thread SetParent implicitly attaches the child thread's input queue to
// the taskbar thread, which caused repeated clicks on the app's taskbar icon
// to fail to minimize the main window. tbAttach must detach that thread-input
// link while keeping the child parented to the taskbar window.
func TestTbAttachDetachesThreadInput(t *testing.T) {
	procCreateWindowEx := user32.NewProc("CreateWindowExW")
	procDestroyWindow := user32.NewProc("DestroyWindow")

	type parentInfo struct {
		hwnd uintptr
		tid  uintptr
	}
	ready := make(chan parentInfo, 1)
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)

		tid, _, _ := procCurrentThreadTb.Call()
		cls := syscall.StringToUTF16Ptr("STATIC")
		hwnd, _, _ := procCreateWindowEx.Call(
			0x08000080, // WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW
			uintptr(unsafe.Pointer(cls)),
			0,
			0x80000000, // WS_POPUP (hidden)
			0, 0, 10, 10,
			0, 0, 0, 0,
		)
		ready <- parentInfo{hwnd: hwnd, tid: tid}
		if hwnd == 0 {
			return
		}
		var m struct {
			hwnd    uintptr
			message uint32
			wp, lp  uintptr
			time    uint32
			pt      [2]int32
			_       uint32
		}
		for {
			r, _, _ := procGetMessageTb.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			procDispatchMsgTb.Call(uintptr(unsafe.Pointer(&m)))
		}
		procDestroyWindow.Call(hwnd)
	}()

	parent := <-ready
	if parent.hwnd == 0 {
		t.Fatal("failed to create hidden parent window")
	}
	defer func() {
		procPostThreadMsgTb.Call(parent.tid, tbQuit, 0, 0)
		<-done
	}()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	childTid, _, _ := procCurrentThreadTb.Call()
	if childTid == parent.tid {
		t.Fatal("expected distinct OS threads for parent and child windows")
	}

	makeChild := func() uintptr {
		cls := syscall.StringToUTF16Ptr("STATIC")
		hwnd, _, _ := procCreateWindowEx.Call(
			0x08000080,
			uintptr(unsafe.Pointer(cls)),
			0,
			0x80000000,
			0, 0, 1, 1,
			0, 0, 0, 0,
		)
		if hwnd == 0 {
			t.Fatal("failed to create hidden child window")
		}
		return hwnd
	}

	// Control check: raw cross-thread SetParent does attach the two threads.
	raw := makeChild()
	st, _, _ := procGetWindowLongPtrTb.Call(raw, ^uintptr(15))
	procSetWindowLongPtrTb.Call(raw, ^uintptr(15), st&^uintptr(0x80000000)|0x40000000|0x04000000)
	procSetParentTb.Call(raw, parent.hwnd)
	attached, _, _ := procAttachThreadInputTb.Call(childTid, parent.tid, 0)
	procDestroyWindow.Call(raw)
	if attached == 0 {
		t.Fatal("expected raw cross-thread SetParent to attach thread input")
	}

	// Under test: tbAttach keeps the parent relationship while detaching input.
	child := makeChild()
	defer procDestroyWindow.Call(child)
	if !tbAttach(child, parent.hwnd) {
		t.Fatal("tbAttach returned false")
	}
	if got := tbParent(child); got != parent.hwnd {
		t.Fatalf("tbParent = 0x%x, want 0x%x", got, parent.hwnd)
	}
	if stillAttached, _, _ := procAttachThreadInputTb.Call(childTid, parent.tid, 0); stillAttached != 0 {
		t.Fatal("tbAttach left child thread input attached to parent thread")
	}
}

// When an auto-hide taskbar retracts and later slides back into view, the
// scanner must not publish an off-screen layout or a transient StartButton-less
// scan that would briefly flash the lyrics to the opposite side before settling.
func TestTbScannerKeepsLayoutAcrossAutoHideRetract(t *testing.T) {
	mon := tbRect{L: 0, T: 0, R: 1920, B: 1080}
	shownBar := tbRect{L: 0, T: 1032, R: 1920, B: 1080}
	retractedBar := tbRect{L: 0, T: 1078, R: 1920, B: 1126}

	curBar := shownBar
	curTaskbar := uintptr(100)
	curTime := time.Date(2027, 1, 2, 11, 0, 0, 0, time.UTC)
	var dirty time.Time

	leftLayout := tbLayout{
		ok:      true,
		win11:   true,
		taskbar: curTaskbar,
		bar:     shownBar,
		dpi:     96,
		left:    tbRect{L: 12, T: 1032, R: 680, B: 1080},
		right:   tbRect{L: 1200, T: 1032, R: 1620, B: 1080},
	}
	transientLayout := tbLayout{
		ok:      true,
		win11:   false,
		taskbar: curTaskbar,
		bar:     shownBar,
		dpi:     96,
		right:   tbRect{L: 1200, T: 1032, R: 1620, B: 1080},
	}
	settledLayout := leftLayout
	settledLayout.left = tbRect{L: 12, T: 1032, R: 640, B: 1080}

	nextScan := leftLayout
	scans := 0
	var got []tbLayout

	st := tbScanState{
		bar:     func() (tbRect, uintptr) { return curBar, curTaskbar },
		visible: func(bar tbRect, taskbar uintptr) bool { return taskbar != 0 && tbBarVisible(bar, mon) },
		scan: func() tbLayout {
			scans++
			return nextScan
		},
		got:   func(l tbLayout) { got = append(got, l) },
		dirty: &dirty,
		now:   func() time.Time { return curTime },
	}

	// Initial visible scan publishes the configured left-side layout.
	st.look()
	if len(got) != 1 || !got[0].same(leftLayout) {
		t.Fatalf("initial got = %d layouts, want leftLayout", len(got))
	}

	// Auto-hide taskbar retracts off-screen: tick and wake must keep the
	// previous layout and skip UIA scans until the bar is visible again.
	curBar = retractedBar
	nextScan = transientLayout
	st.tick()
	st.look()
	if len(got) != 1 || scans != 1 {
		t.Fatalf("while retracted: got=%d scans=%d, want 1 and 1", len(got), scans)
	}

	// Taskbar slides back onto the monitor, but the first UIA scan misses
	// StartButton: keep the previous layout and schedule a dirty retry instead
	// of briefly moving the lyrics to the tray side.
	curBar = shownBar
	st.tick()
	if len(got) != 1 || scans != 2 || dirty.IsZero() {
		t.Fatalf("on transient reopen: got=%d scans=%d dirty=%v, want 1, 2, non-zero", len(got), scans, dirty)
	}

	// After the settle window, the dirty retry rescans and publishes the
	// settled Windows 11 layout without ever emitting the tray-only fallback.
	nextScan = settledLayout
	curTime = curTime.Add(400 * time.Millisecond)
	st.tick()
	if len(got) != 2 || !got[1].same(settledLayout) || !dirty.IsZero() {
		t.Fatalf("after settle: got=%d lastWin11=%v dirty=%v, want 2, true, zero", len(got), got[len(got)-1].win11, dirty)
	}
}
