package logbuf

import (
	"errors"
	"testing"
)

func fillPattern(n int, start uint64) []byte {
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = byte((start + uint64(i)) % 251)
	}
	return out
}

func TestNewCapValidation(t *testing.T) {
	ok := []int{65536, 131072, 1 << 20, 1 << 30}
	for _, c := range ok {
		if _, err := New(c); err != nil {
			t.Fatalf("New(%d) 应成功: %v", c, err)
		}
	}
	bad := []int{-1, 0, 1024, 65535, 100000, 65536 * 3, MaxCap + 1}
	for _, c := range bad {
		if _, err := New(c); err == nil {
			t.Fatalf("New(%d) 应失败", c)
		} else if !errors.Is(err, ErrBadCap) {
			t.Fatalf("New(%d) 错误类型不对: %v", c, err)
		}
	}
}

func TestAppendOverwriteAndReadView(t *testing.T) {
	r, _ := New(65536)
	if r.Cap() != 65536 || r.Total() != 0 || r.Epoch() != 0 || r.ViewAbs() != 0 {
		t.Fatalf("初始状态不对")
	}
	const total = 100000
	r.Append(fillPattern(total, 0))
	if r.Total() != total {
		t.Fatalf("total=%d 期望 %d", r.Total(), total)
	}
	got := r.ReadView(false)
	if len(got) != 65536 {
		t.Fatalf("默认视图长度=%d 期望 65536", len(got))
	}
	want := fillPattern(65536, total-65536)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("覆盖后数据第 %d 字节不符", i)
		}
	}
	// 分块追加：模拟分块读取
	r2, _ := New(65536)
	for i := 0; i < total; i += 25 {
		n := 25
		if i+n > total {
			n = total - i
		}
		r2.Append(fillPattern(n, uint64(i)))
	}
	got2 := r2.ReadView(false)
	if len(got2) != 65536 {
		t.Fatalf("分块追加后视图长度=%d", len(got2))
	}
	for i := 0; i < 65536; i++ {
		if got2[i] != byte((total-65536+i)%251) {
			t.Fatalf("分块追加后第 %d 字节不符", i)
		}
	}
}

func TestReadFromCursorSemantics(t *testing.T) {
	r, _ := New(65536)
	r.Append(fillPattern(100000, 0))
	// since 在环内
	data, tr, dropped, epochOK, err := r.ReadFrom(34464, 0)
	if err != nil || tr || dropped != 0 || !epochOK || len(data) != 65536 {
		t.Fatalf("since=floor 应为未截断 65536 字节: len=%d tr=%v dropped=%d epochOK=%v err=%v", len(data), tr, dropped, epochOK, err)
	}
	// 中间游标
	data, tr, dropped, epochOK, err = r.ReadFrom(40000, 0)
	if err != nil || tr || dropped != 0 || !epochOK || len(data) != 60000 {
		t.Fatalf("since=40000 期望 60000 字节: len=%d tr=%v dropped=%d e=%v err=%v", len(data), tr, dropped, epochOK, err)
	}
	if data[0] != byte(40000%251) {
		t.Fatalf("游标起点数据不符")
	}
	// 被覆盖：恰好 cap 字节，dropped=(total-cap)-since
	data, tr, dropped, epochOK, err = r.ReadFrom(10000, 0)
	if err != nil || !tr || dropped != 34464-10000 || !epochOK || len(data) != 65536 {
		t.Fatalf("被覆盖游标: len=%d tr=%v dropped=%d epochOK=%v err=%v", len(data), tr, dropped, epochOK, err)
	}
	if data[0] != byte(34464%251) {
		t.Fatalf("被覆盖后应从 total-cap 开始返回")
	}
	// since == total：空结果不报错
	data, tr, dropped, epochOK, err = r.ReadFrom(100000, 0)
	if err != nil || tr || dropped != 0 || !epochOK || len(data) != 0 {
		t.Fatalf("since=total 应为空: len=%d err=%v", len(data), err)
	}
	// since > total：错误
	if _, _, _, _, err = r.ReadFrom(100001, 0); !errors.Is(err, ErrSinceExceedsTotal) {
		t.Fatalf("since>total 应返回 ErrSinceExceedsTotal，实际 %v", err)
	}
	// epoch 不符：返回默认视图，truncated=false dropped=0 epochOK=false
	data, tr, dropped, epochOK, err = r.ReadFrom(5, 99)
	if err != nil || tr || dropped != 0 || epochOK || len(data) != 65536 {
		t.Fatalf("epoch 不符语义不对: len=%d tr=%v dropped=%d epochOK=%v err=%v", len(data), tr, dropped, epochOK, err)
	}
}

func TestReadFromUnfilledRing(t *testing.T) {
	r, _ := New(65536)
	r.Append([]byte("hello"))
	data, tr, dropped, epochOK, err := r.ReadFrom(0, 0)
	if err != nil || tr || dropped != 0 || !epochOK || string(data) != "hello" {
		t.Fatalf("小数据读取不对: %q %v %v %v %v", data, tr, dropped, epochOK, err)
	}
	if _, _, _, _, err := r.ReadFrom(6, 0); !errors.Is(err, ErrSinceExceedsTotal) {
		t.Fatalf("since>total 应报错")
	}
}

func TestSoftClearSemantics(t *testing.T) {
	r, _ := New(65536)
	r.Append(fillPattern(5000, 0))
	seqBefore := r.NotifySeq()
	ch := r.WaitChan()
	cleared := r.SoftClear()
	if cleared != 5000 {
		t.Fatalf("cleared=%d 期望 5000", cleared)
	}
	select {
	case <-ch:
	default:
		t.Fatalf("软清应唤醒等待者")
	}
	if r.Epoch() != 1 || r.ViewAbs() != 5000 || r.Total() != 5000 || r.NotifySeq() != seqBefore+1 {
		t.Fatalf("软清后状态不对: epoch=%d view=%d total=%d seq=%d", r.Epoch(), r.ViewAbs(), r.Total(), r.NotifySeq())
	}
	if len(r.ReadView(false)) != 0 {
		t.Fatalf("软清后默认视图应为空")
	}
	if len(r.ReadView(true)) != 5000 {
		t.Fatalf("软清不动环内字节，full 仍应读到 5000")
	}
	// 旧 epoch 游标：返回当前默认视图（空），truncated=false dropped=0 epochOK=false
	data, tr, dropped, epochOK, err := r.ReadFrom(0, 0)
	if err != nil || tr || dropped != 0 || epochOK || len(data) != 0 {
		t.Fatalf("旧 epoch 应返回当前默认视图: len=%d tr=%v d=%d ok=%v err=%v", len(data), tr, dropped, epochOK, err)
	}
	// 软清后追加，新 epoch 正常增量
	r.Append(fillPattern(100, 5000))
	if r.Epoch() != 1 || r.Total() != 5100 {
		t.Fatalf("epoch 不应因追加改变")
	}
	data, tr, dropped, epochOK, err = r.ReadFrom(5000, 1)
	if err != nil || tr || dropped != 0 || !epochOK || len(data) != 100 {
		t.Fatalf("软清后新 epoch 增量不对: len=%d tr=%v d=%d ok=%v err=%v", len(data), tr, dropped, epochOK, err)
	}
	// 连续软清：epoch 递增，空视图 cleared=0
	if c := r.SoftClear(); c != 100 {
		t.Fatalf("第二次软清 cleared=%d 期望 100", c)
	}
	if c := r.SoftClear(); c != 0 || r.Epoch() != 3 {
		t.Fatalf("空视图软清 cleared 应为 0，epoch=3，实际 %d/%d", c, r.Epoch())
	}
	// 旧 epoch=1 与当前 3 不符
	_, _, _, epochOK, _ = r.ReadFrom(5000, 1)
	if epochOK {
		t.Fatalf("旧 epoch 应判定不符")
	}
}

func TestSoftClearFullRing(t *testing.T) {
	r, _ := New(65536)
	r.Append(fillPattern(70000, 0))
	c := r.SoftClear()
	if c != 65536 {
		t.Fatalf("满环软清 cleared=%d 期望 65536", c)
	}
	if len(r.ReadView(false)) != 0 || len(r.ReadView(true)) != 65536 {
		t.Fatalf("满环软清后视图不对")
	}
}

func TestMarkSemantics(t *testing.T) {
	r, _ := New(65536)
	if _, _, _, _, has := r.ReadMark(); has {
		t.Fatalf("初始不应有标记")
	}
	r.Append(fillPattern(70000, 0))
	prev, hadPrev, mark := r.SetMark()
	if hadPrev || prev != 0 || mark != 70000 {
		t.Fatalf("首次 SetMark 返回值不对: prev=%d had=%v mark=%d", prev, hadPrev, mark)
	}
	r.Append(fillPattern(10, 70000))
	data, tr, dropped, m, has := r.ReadMark()
	if !has || tr || dropped != 0 || m != 70000 || len(data) != 10 {
		t.Fatalf("标记读取不对: len=%d tr=%v d=%d m=%d has=%v", len(data), tr, dropped, m, has)
	}
	if data[0] != byte(70000%251) {
		t.Fatalf("标记后数据内容不符")
	}
	// 再写入 70000 字节，标记被覆盖：total=140010，floor=74474，dropped=4474
	r.Append(fillPattern(70000, 70010))
	total := r.Total()
	data, tr, dropped, m, has = r.ReadMark()
	if !has || !tr || len(data) != 65536 {
		t.Fatalf("标记被覆盖时应返回恰好 cap 字节且 truncated: len=%d tr=%v has=%v", len(data), tr, has)
	}
	if dropped != (total-65536)-70000 {
		t.Fatalf("dropped=%d 期望 %d", dropped, (total-65536)-70000)
	}
	if m+dropped+uint64(len(data)) != total {
		t.Fatalf("mark+dropped+bytes 应等于 total: %d+%d+%d != %d", m, dropped, len(data), total)
	}
	// 再次 SetMark 返回上一次值
	prev, hadPrev, mark2 := r.SetMark()
	if !hadPrev || prev != 70000 || mark2 != total {
		t.Fatalf("第二次 SetMark 返回不对: prev=%d had=%v mark=%d", prev, hadPrev, mark2)
	}
	// 软清不影响标记
	r.SoftClear()
	data, tr, dropped, m, has = r.ReadMark()
	if !has || tr || dropped != 0 || m != total || len(data) != 0 {
		t.Fatalf("软清不应影响标记: has=%v tr=%v d=%d m=%d len=%d", has, tr, dropped, m, len(data))
	}
}

func TestNotifyBroadcast(t *testing.T) {
	r, _ := New(65536)
	ch := r.WaitChan()
	seq := r.NotifySeq()
	r.Append([]byte("x"))
	select {
	case <-ch:
	default:
		t.Fatalf("Append 后旧等待通道应关闭")
	}
	if r.NotifySeq() != seq+1 {
		t.Fatalf("notifySeq 应递增")
	}
	ch2 := r.WaitChan()
	if ch2 == ch {
		t.Fatalf("应创建新的等待通道")
	}
	r.Append(nil) // 空追加不通知
	select {
	case <-ch2:
		t.Fatalf("空追加不应唤醒")
	default:
	}
}

func TestResetForRebuild(t *testing.T) {
	r, _ := New(65536)
	r.Append(fillPattern(70000, 0))
	r.SetMark()
	r.SoftClear()
	oldEpoch := r.Epoch()
	r.ResetForRebuild(oldEpoch)
	if r.Total() != 0 || r.ViewAbs() != 0 || r.Epoch() != oldEpoch+1 || r.NotifySeq() != 0 {
		t.Fatalf("重建后状态不对: total=%d view=%d epoch=%d seq=%d", r.Total(), r.ViewAbs(), r.Epoch(), r.NotifySeq())
	}
	if _, _, _, _, has := r.ReadMark(); has {
		t.Fatalf("重建后不应有标记")
	}
	if len(r.ReadView(true)) != 0 {
		t.Fatalf("重建后环应为空")
	}
	// 旧 epoch 客户端被识别为 epoch 不符
	data, tr, dropped, epochOK, err := r.ReadFrom(0, oldEpoch)
	if err != nil || tr || dropped != 0 || epochOK || len(data) != 0 {
		t.Fatalf("重建后旧 epoch 应返回空默认视图: len=%d tr=%v d=%d ok=%v err=%v", len(data), tr, dropped, epochOK, err)
	}
	r.Append([]byte("new"))
	if string(r.ReadView(false)) != "new" {
		t.Fatalf("重建后追加读取不对")
	}
}
