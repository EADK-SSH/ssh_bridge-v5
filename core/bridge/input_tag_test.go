package bridge

import (
	"testing"
	"time"
)

func TestInputTagRecordingAndRanges(t *testing.T) {
	ch := newSerialChannel(SerialSpec{Name: "b", Enabled: false}, 0, nil, time.Now, "")
	defer ch.shutdown()

	if got := ch.RecordInput(InputKindHuman); got != 0 {
		t.Fatalf("human tag id = %d, want 0", got)
	}
	if tags := ch.InputTagsRange(0, 0); len(tags) != 0 {
		t.Fatalf("initial human should not append tag, got %+v", tags)
	}

	if id := ch.RecordInput(InputKindAgent); id != 1 {
		t.Fatalf("first agent id = %d, want 1", id)
	}
	ch.publishRX([]byte("a\n"))
	if id := ch.RecordInput(InputKindHuman); id != 0 {
		t.Fatalf("human tag id = %d, want 0", id)
	}
	ch.RecordInput(InputKindHuman) // 连续人工输入不重复记录
	ch.publishRX([]byte("h\n"))
	if id := ch.RecordInput(InputKindAgent); id != 2 {
		t.Fatalf("second agent id = %d, want 2", id)
	}
	ch.publishRX([]byte("b\n"))

	all := ch.InputTagsRange(0, 6)
	if len(all) != 3 {
		t.Fatalf("all tags = %+v, want 3 entries", all)
	}
	if all[0].Kind != InputKindAgent || all[0].ID != 1 || all[0].Offset != 0 {
		t.Fatalf("tag[0] = %+v", all[0])
	}
	if all[1].Kind != InputKindHuman || all[1].ID != 0 || all[1].Offset != 2 {
		t.Fatalf("tag[1] = %+v", all[1])
	}
	if all[2].Kind != InputKindAgent || all[2].ID != 2 || all[2].Offset != 4 {
		t.Fatalf("tag[2] = %+v", all[2])
	}

	// since=1 时先返回锚点（offset 0 的 agent 1），再附带区间内新标签。
	ranged := ch.InputTagsRange(1, 6)
	if len(ranged) != 3 || ranged[0].ID != 1 || ranged[0].Offset != 0 || ranged[1].Kind != InputKindHuman || ranged[2].ID != 2 {
		t.Fatalf("ranged tags = %+v", ranged)
	}
	// since 恰好落在 human 边界：锚点应为 human，后面只有第二个 agent。
	atHuman := ch.InputTagsRange(2, 6)
	if len(atHuman) != 2 || atHuman[0].Kind != InputKindHuman || atHuman[1].ID != 2 {
		t.Fatalf("atHuman = %+v", atHuman)
	}
	// until 落在标签之后、字节之前时不应包含未来标签。
	before := ch.InputTagsRange(4, 4)
	if len(before) != 1 || before[0].ID != 2 {
		t.Fatalf("before = %+v", before)
	}
}
