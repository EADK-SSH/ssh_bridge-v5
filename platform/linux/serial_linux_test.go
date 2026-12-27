//go:build linux

package linux

import (
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"

	"ssh-bridge-v5/platform/common"
)

// rawTIOCMGET 在同一个 fd 上直接读 TIOCMGET 位图（验证 SetLine 真实改变 MCR 输出线）。
func rawTIOCMGET(t *testing.T, fd int) int32 {
	t.Helper()
	var bits int32
	if err := ioctl(fd, ioctlTIOCMGET, unsafe.Pointer(&bits)); err != nil {
		t.Fatalf("TIOCMGET: %v", err)
	}
	return bits
}

func stdParams(dev string) common.SerialParams {
	return common.SerialParams{
		Path: dev, BaudRate: 115200, DataBits: 8, Parity: common.ParityNone,
		StopBits: common.Stop1, FlowControl: common.FlowNone, DTR: true, RTS: true,
	}
}

// TestRealTTYSetLine 在真实 /dev/ttyS0 上验证：打开默认置 DTR|RTS；SetLine 真实清除/置位 MCR 位。
// 注意：该 8250 驱动上新开一次设备会把 MCR 复位为默认值，所以必须在本进程同一 fd 上读 TIOCMGET。
func TestRealTTYSetLine(t *testing.T) {
	const dev = "/dev/ttyS0"
	if _, err := os.Stat(dev); err != nil {
		t.Skipf("no %s on this host", dev)
	}
	prov := Provider()
	if prov == nil {
		t.Fatal("Provider() returned nil")
	}
	sp, err := prov.Open(stdParams(dev))
	if err != nil {
		t.Fatalf("open %s: %v", dev, err)
	}
	defer sp.Close()
	lp, ok := sp.(*serialPort)
	if !ok {
		t.Fatalf("unexpected port type %T", sp)
	}
	bits := rawTIOCMGET(t, lp.fd)
	if bits&tiocmDTR == 0 || bits&tiocmRTS == 0 {
		t.Fatalf("open should set DTR|RTS: bits=0x%x", bits)
	}
	f, tt := false, true
	if err := sp.SetLine(&f, &f); err != nil {
		t.Fatalf("SetLine(false,false): %v", err)
	}
	bits = rawTIOCMGET(t, lp.fd)
	if bits&(tiocmDTR|tiocmRTS) != 0 {
		t.Fatalf("DTR|RTS should be cleared: bits=0x%x", bits)
	}
	if err := sp.SetLine(&tt, nil); err != nil {
		t.Fatalf("SetLine(true,nil): %v", err)
	}
	bits = rawTIOCMGET(t, lp.fd)
	if bits&tiocmDTR == 0 || bits&tiocmRTS != 0 {
		t.Fatalf("only DTR should be set: bits=0x%x", bits)
	}
	if err := sp.SetLine(nil, &tt); err != nil {
		t.Fatalf("SetLine(nil,true): %v", err)
	}
	bits = rawTIOCMGET(t, lp.fd)
	if bits&(tiocmDTR|tiocmRTS) != (tiocmDTR | tiocmRTS) {
		t.Fatalf("DTR|RTS should be set: bits=0x%x", bits)
	}
	// ModemLines / ErrorCounters 在真实 UART 上应可查询
	if _, err := sp.ModemLines(); err != nil {
		t.Fatalf("ModemLines: %v", err)
	}
	if ec, ok := sp.ErrorCounters(); !ok {
		t.Fatal("ErrorCounters should be supported on real UART")
	} else if ec.Frame != 0 || ec.Overrun != 0 {
		// 只断言可读且为非负计数（uint64 恒非负），避免受驱动历史累计影响
		_ = ec
	}
	if err := sp.SendBreak(); err != nil {
		t.Fatalf("SendBreak: %v", err)
	}
}

// TestRealTTYConfigure 验证真实 UART 上标准波特率与 BOTHER 非标波特率的 termios 落地。
func TestRealTTYConfigure(t *testing.T) {
	const dev = "/dev/ttyS0"
	if _, err := os.Stat(dev); err != nil {
		t.Skipf("no %s on this host", dev)
	}
	sp, err := Provider().Open(stdParams(dev))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sp.Close()
	lp := sp.(*serialPort)

	checkSpeed := func(wantStd uint32) {
		t.Helper()
		var t2 termios2
		if err := ioctl(lp.fd, ioctlTCGETS2, unsafe.Pointer(&t2)); err != nil {
			t.Fatalf("TCGETS2: %v", err)
		}
		if t2.Cflag&cflagCBAUD != wantStd {
			t.Fatalf("cflag baud=0x%x want 0x%x", t2.Cflag&cflagCBAUD, wantStd)
		}
	}
	p := stdParams(dev)
	p.BaudRate = 9600
	if err := configure(lp.fd, p); err != nil {
		t.Fatalf("configure 9600: %v", err)
	}
	checkSpeed(baudTable[9600])
	// 非标波特率：本机 8250 的 uartclk/16=115200，超过上限的 123456 会被驱动静默回退到旧速率
	// （已实测），所以这里用驱动上限以内、非标准表的 50000 验证 BOTHER 落地。
	p.BaudRate = 50000
	if err := configure(lp.fd, p); err != nil {
		t.Fatalf("configure 50000: %v", err)
	}
	var t2 termios2
	if err := ioctl(lp.fd, ioctlTCGETS2, unsafe.Pointer(&t2)); err != nil {
		t.Fatalf("TCGETS2: %v", err)
	}
	if t2.Cflag&cflagCBAUD != cflagBOTHER || t2.Ispeed != 50000 || t2.Ospeed != 50000 {
		t.Fatalf("BOTHER not applied: cflag=0x%x ispeed=%d ospeed=%d", t2.Cflag&cflagCBAUD, t2.Ispeed, t2.Ospeed)
	}
	if err := configure(lp.fd, stdParams(dev)); err != nil {
		t.Fatalf("restore 115200: %v", err)
	}
	checkSpeed(baudTable[115200])
}

// TestRealTTYEnumAndDeadDevice 验证枚举与死设备错误路径。
func TestRealTTYEnumAndDeadDevice(t *testing.T) {
	prov := Provider()
	ports := prov.EnumPorts()
	if len(ports) == 0 {
		t.Skip("no serial ports on this host")
	}
	found := false
	for _, p := range ports {
		if p.Device != p.Path || !strings.HasPrefix(p.Device, "/dev/tty") {
			t.Fatalf("bad port entry: %+v", p)
		}
		if strings.Contains(p.Path, "/dev/pts") {
			t.Fatalf("pty leaked into enum: %+v", p)
		}
		if p.Device == "/dev/ttyS0" {
			found = true
		}
	}
	if !found {
		t.Fatalf("/dev/ttyS0 not in enum: %+v", ports)
	}
	if _, err := prov.Open(stdParams("/dev/ttyS9")); err == nil {
		t.Fatal("open /dev/ttyS9 should fail")
	}
}

// TestReadTimeoutReturnsNoData 验证真实 ttyS0 无输入时 Read 按超时返回 (0,nil) 而不是阻塞到超时之后很久。
func TestReadTimeoutReturnsNoData(t *testing.T) {
	const dev = "/dev/ttyS0"
	if _, err := os.Stat(dev); err != nil {
		t.Skipf("no %s on this host", dev)
	}
	sp, err := Provider().Open(stdParams(dev))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer sp.Close()
	buf := make([]byte, 64)
	t0 := time.Now()
	n, err := sp.Read(buf, 150*time.Millisecond)
	el := time.Since(t0)
	if err != nil || n != 0 {
		t.Fatalf("expected (0,nil), got (%d,%v)", n, err)
	}
	if el < 100*time.Millisecond || el > 800*time.Millisecond {
		t.Fatalf("timeout window off: %v", el)
	}
}
