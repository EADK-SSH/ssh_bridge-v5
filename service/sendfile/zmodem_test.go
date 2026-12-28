package sendfile

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeRing struct {
	mu    sync.Mutex
	data  []byte
	epoch uint32
}

func (r *fakeRing) Total() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return uint64(len(r.data))
}

func (r *fakeRing) Epoch() uint32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epoch
}

func (r *fakeRing) ReadFrom(since uint64, epoch uint32) ([]byte, bool, uint64, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if epoch != r.epoch {
		return nil, false, 0, false, nil
	}
	if since > uint64(len(r.data)) {
		return nil, false, 0, true, errors.New("since exceeds total")
	}
	return append([]byte(nil), r.data[since:]...), false, 0, true, nil
}

func (r *fakeRing) push(p []byte) {
	r.mu.Lock()
	r.data = append(r.data, p...)
	r.mu.Unlock()
}

type testZmodemReceiver struct {
	t           *testing.T
	ring        *fakeRing
	in          []byte
	expectData  bool
	dataHeader  zmHeader
	payload     []byte
	received    []byte
	filename    string
	meta        string
	fileCRCReq  bool
	rzinits     int
	zrposSent   int
	resyncOnce  bool
	didResync   bool
	done        bool
	sawOO       bool
	fileCounter int
}

func testHexHeader(typ byte, hdr [4]byte) []byte {
	raw := []byte{typ & 0x7f, hdr[0], hdr[1], hdr[2], hdr[3]}
	crc := zmCRC16(raw)
	out := []byte{zmZPAD, zmZPAD, zmZDLE, zmZHEX}
	const digits = "0123456789abcdef"
	for _, b := range raw {
		out = append(out, digits[b>>4], digits[b&0x0f])
	}
	out = append(out, digits[crc>>12], digits[(crc>>8)&0x0f], digits[(crc>>4)&0x0f], digits[crc&0x0f])
	out = append(out, '\r', '\n'|0x80, zmXON)
	return out
}

func (r *testZmodemReceiver) sendRinit() {
	hdr := [4]byte{0x00, 0x08, 0x00, zmCANFC32 | zmCANFDX | 0x02}
	r.ring.push(testHexHeader(zmZRINIT, hdr))
	r.rzinits++
}

func (r *testZmodemReceiver) sendHeader(typ byte, pos uint32) {
	hdr := posBytes(pos)
	r.ring.push(testHexHeader(typ, hdr))
}

func (r *testZmodemReceiver) feed(p []byte) error {
	r.in = append(r.in, p...)
	for {
		if r.done {
			// 结束阶段接收 OO
			idx := bytes.Index(r.in, []byte("OO"))
			if idx >= 0 {
				r.sawOO = true
				r.done = false
				r.in = r.in[:0]
			}
			return nil
		}
		if r.expectData {
			data, term, n, ok, needMore := testParseDataFrame(r.in, r.dataHeader.crc32)
			if needMore {
				return nil
			}
			if !ok {
				r.t.Fatalf("receiver: bad data frame: %s", hex.EncodeToString(r.in[:min(len(r.in), 64)]))
			}
			r.in = r.in[n:]
			r.expectData = false
			if r.dataHeader.typ == zmZFILE {
				parts := bytes.Split(data, []byte{0})
				if len(parts) < 2 {
					r.t.Fatalf("bad ZFILE info %q", data)
				}
				r.filename = string(parts[0])
				r.meta = string(parts[1])
				if term != zmZCRCW {
					r.t.Fatalf("ZFILE subpacket terminator = %q", term)
				}
				r.sendHeader(zmZRPOS, 0)
				continue
			}
			if r.dataHeader.typ == zmZDATA {
				if r.resyncOnce && !r.didResync {
					r.didResync = true
					r.zrposSent++
					r.sendHeader(zmZRPOS, 0)
					r.received = r.received[:0]
					continue
				}
				if int(r.dataHeader.pos) != len(r.received) {
					r.zrposSent++
					r.sendHeader(zmZRPOS, uint32(len(r.received)))
					continue
				}
				r.received = append(r.received, data...)
				r.sendHeader(zmZACK, uint32(len(r.received)))
				continue
			}
			continue
		}
		// 等待头
		if len(r.in) == 0 {
			return nil
		}
		h, consumed, needMore, skip := parseZmHeader(r.in)
		if consumed > 0 {
			r.in = r.in[consumed:]
			switch h.typ {
			case zmZRQINIT:
				r.sendRinit()
			case zmZFILE:
				r.dataHeader = h
				r.expectData = true
			case zmZDATA:
				r.dataHeader = h
				r.expectData = true
			case zmZEOF:
				if uint32(len(r.received)) != h.pos {
					r.sendHeader(zmZRPOS, uint32(len(r.received)))
				} else if !bytes.Equal(r.received, r.payload) {
					r.t.Fatalf("payload mismatch on ZEOF: got %d want %d", len(r.received), len(r.payload))
				} else {
					r.sendRinit()
				}
			case zmZFIN:
				r.ring.push(testHexHeader(zmZFIN, [4]byte{}))
				r.done = true
			case zmZCRC:
				r.sendHeader(zmZCRC, zmCRC32(r.payload))
			}
			continue
		}
		if skip > 0 {
			r.in = r.in[skip:]
			continue
		}
		if needMore {
			return nil
		}
	}
}

func testParseDataFrame(buf []byte, crc32 bool) (data []byte, term byte, consumed int, ok bool, needMore bool) {
	idx := 0
	for idx < len(buf) {
		c := buf[idx]
		if c == zmXON || c == zmXOFF {
			idx++
			continue
		}
		if c == zmZDLE {
			if idx+1 >= len(buf) {
				return nil, 0, 0, false, true
			}
			e := buf[idx+1]
			if e == zmZCRCE || e == zmZCRCG || e == zmZCRCQ || e == zmZCRCW {
				term = e
				idx += 2
				if crc32 {
					var sent uint32
					for k := 0; k < 4; k++ {
						v, ni, vok, more := zmReadEscaped(buf, idx)
						if more {
							return nil, 0, 0, false, true
						}
						if !vok {
							return nil, 0, 0, false, false
						}
						sent |= uint32(v) << (8 * k)
						idx = ni
					}
					want := zmCRC32(append(append([]byte(nil), data...), term))
					if sent != want {
						return nil, 0, 0, false, false
					}
					return data, term, idx, true, false
				}
				var sent uint16
				for k := 0; k < 2; k++ {
					v, ni, vok, more := zmReadEscaped(buf, idx)
					if more {
						return nil, 0, 0, false, true
					}
					if !vok {
						return nil, 0, 0, false, false
					}
					sent = sent<<8 | uint16(v)
					idx = ni
				}
				want := zmCRC16(append(append([]byte(nil), data...), term))
				if sent != want {
					return nil, 0, 0, false, false
				}
				return data, term, idx, true, false
			}
		}
		v, ni, vok, more := zmReadEscaped(buf, idx)
		if more {
			return nil, 0, 0, false, true
		}
		if !vok {
			return nil, 0, 0, false, false
		}
		data = append(data, v)
		idx = ni
	}
	return nil, 0, 0, false, true
}

func runZmodemEngine(t *testing.T, payload []byte, filename string, resyncOnce bool, rinitBefore bool) (*testZmodemReceiver, error) {
	t.Helper()
	ring := &fakeRing{}
	recv := &testZmodemReceiver{t: t, ring: ring, payload: payload, resyncOnce: resyncOnce}
	if rinitBefore {
		recv.sendRinit()
	}
	x := &xfer{ctx: context.Background(), ring: ring, deadline: time.Now().Add(15 * time.Second)}
	x.arm()
	x.writeFn = func(p []byte) error { return recv.feed(p) }
	z := &zmSender{x: x, m: NewManager(), chName: "test", payload: payload, filename: filename}
	err := z.run()
	return recv, err
}

func TestZmodemPureGoPayloads(t *testing.T) {
	base := make([]byte, 3500)
	for i := range base {
		base[i] = byte(i * 37)
	}
	// 覆盖所有特殊转义字节。
	copy(base[100:], []byte{0x00, 0x18, 0x11, 0x13, 0x10, 0x90, '\r', '@', '\r', 0xff, 0x8d, 0x91, 0x93, 0x7f})
	cases := []struct {
		name string
		data []byte
	}{
		{"multi-chunk-binary", base},
		{"exact-2048", bytes.Repeat([]byte{0x18, 0x11, 0x41, 0x00}, 512)},
		{"tiny", []byte("hello zmodem\n")},
		{"empty", []byte{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recv, err := runZmodemEngine(t, tc.data, "测试文件.bin", false, true)
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if !recv.sawOO {
				t.Fatalf("sender did not finish with OO")
			}
			if !bytes.Equal(recv.received, tc.data) {
				t.Fatalf("payload mismatch: got %d want %d", len(recv.received), len(tc.data))
			}
			if recv.filename != "测试文件.bin" {
				t.Fatalf("filename=%q", recv.filename)
			}
			if !strings.Contains(recv.meta, " ") {
				t.Fatalf("meta=%q", recv.meta)
			}
		})
	}
}

func TestZmodemPureGoResyncAndDelayedRinit(t *testing.T) {
	payload := bytes.Repeat([]byte("resync-test-"), 300)
	recv, err := runZmodemEngine(t, payload, "resume.bin", true, false)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if recv.zrposSent != 1 || !recv.didResync {
		t.Fatalf("resync count=%d did=%v", recv.zrposSent, recv.didResync)
	}
	if !bytes.Equal(recv.received, payload) {
		t.Fatalf("payload mismatch after resync")
	}
	if !recv.sawOO {
		t.Fatalf("missing OO")
	}
}

func TestZmodemParserRoundTrip(t *testing.T) {
	s := &zmSender{crc32: true, turbo: false}
	var stream []byte
	hdr := []byte{0x18, 0x11, 0x13, 0x10}
	for _, typ := range []byte{zmZFILE, zmZDATA, zmZEOF} {
		out := []byte{zmZPAD, zmZDLE, zmZBIN32}
		out = s.encByte(out, typ)
		for _, b := range hdr {
			out = s.encByte(out, b)
		}
		crc := uint32(0xffffffff)
		crc = zmUpdCRC32(typ, crc)
		for _, b := range hdr {
			crc = zmUpdCRC32(b, crc)
		}
		crc = ^crc
		for i := 0; i < 4; i++ {
			out = s.encByte(out, byte(crc))
			crc >>= 8
		}
		stream = append(stream, out...)
	}
	for len(stream) > 0 {
		h, n, more, skip := parseZmHeader(stream)
		if more || n == 0 {
			t.Fatalf("parse failed: n=%d more=%v skip=%d head=%s", n, more, skip, hex.EncodeToString(stream[:min(len(stream), 48)]))
		}
		if !h.crc32 {
			t.Fatalf("expected crc32 header")
		}
		stream = stream[n:]
	}
}