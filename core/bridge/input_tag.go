package bridge

import "sort"

// 输入来源标签：用于网页终端区分「人输入/返回」（默认色）与「Agent 每次输入/返回」
// （略有差异的随机微调色）。标签不写入日志环字节，不影响 /log 原文、下载与 Agent 读取。
const (
	InputKindAgent = "agent"
	InputKindHuman = "human"
	maxInputTags   = 1024
)

// InputTag 记录一次输入发生时日志环的绝对偏移；Offset 之后的新输出归属该次输入。
type InputTag struct {
	Offset uint64 `json:"offset"`
	ID     uint64 `json:"id"`
	Kind   string `json:"kind"`
}

// RecordInput 记录一次通道输入来源。Agent 每次调用生成新的递增 ID（作为颜色种子）；
// 人输入只需在最近一次为 Agent 时补一个人工边界（默认色），连续人工输入不重复记录。
// 返回本次 Agent 标签 ID（human 固定为 0）。
func (c *SerialChannel) RecordInput(kind string) uint64 {
	if kind != InputKindAgent {
		kind = InputKindHuman
	}
	c.tagMu.Lock()
	defer c.tagMu.Unlock()
	off := c.ring.Total()
	if kind == InputKindHuman {
		if len(c.inputTags) == 0 || c.inputTags[len(c.inputTags)-1].Kind == InputKindHuman {
			return 0
		}
		c.inputTags = append(c.inputTags, InputTag{Offset: off, Kind: InputKindHuman})
		c.trimInputTagsLocked()
		return 0
	}
	c.nextInputTagID++
	c.inputTags = append(c.inputTags, InputTag{Offset: off, ID: c.nextInputTagID, Kind: InputKindAgent})
	c.trimInputTagsLocked()
	return c.nextInputTagID
}

func (c *SerialChannel) trimInputTagsLocked() {
	if len(c.inputTags) <= maxInputTags {
		return
	}
	cut := len(c.inputTags) - maxInputTags
	copy(c.inputTags, c.inputTags[cut:])
	c.inputTags = c.inputTags[:maxInputTags]
}

// InputTagsRange 返回从 since 到 until 的输入来源标签（供 /log?tags=1 与 /ws/log?tags=1）：
// 以「since 时刻生效的最近标签」（若存在）开头，再按 Offset 升序附上 (since, until] 内全部标签。
// 返回的标签可能带 Offset < since（锚点），调用方应按起点 0 处理。
func (c *SerialChannel) InputTagsRange(since, until uint64) []InputTag {
	c.tagMu.Lock()
	defer c.tagMu.Unlock()
	if len(c.inputTags) == 0 {
		return nil
	}
	tags := make([]InputTag, len(c.inputTags))
	copy(tags, c.inputTags)
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].Offset < tags[j].Offset })

	anchor := -1
	for i := range tags {
		if tags[i].Offset <= since {
			anchor = i
		} else {
			break
		}
	}
	out := make([]InputTag, 0, 4)
	if anchor >= 0 {
		out = append(out, tags[anchor])
	}
	for i := anchor + 1; i < len(tags); i++ {
		if tags[i].Offset > until {
			break
		}
		if tags[i].Offset > since {
			out = append(out, tags[i])
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
