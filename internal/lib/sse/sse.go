package sse

import (
	"bufio"
	"bytes"
	"io"
	"iter"
)

// OpenAI 的结束事件在一行里带着完整的回复和加密的推理内容，可能有几 MB。
const maxLine = 32 << 20

type Event struct {
	Type string
	Data []byte
}

// 每个事件的 Data 都是新分配的，调用方可以一直留着。
// 和 SSE 的规范不同，流正常结束时还没有空行收尾的事件也交出，否则最后一段回复会丢掉。
func Events(r io.Reader) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		scanner := bufio.NewScanner(r)
		scanner.Buffer(nil, maxLine)
		var typ string
		var data []byte
		dispatch := func() bool {
			if len(data) == 0 {
				typ = ""
				return true
			}
			ev := Event{Type: typ, Data: data[:len(data)-1]}
			typ, data = "", nil
			return yield(ev, nil)
		}
		for scanner.Scan() {
			line := scanner.Bytes()
			if len(line) == 0 {
				if !dispatch() {
					return
				}
				continue
			}
			name, value, _ := bytes.Cut(line, []byte(":"))
			value = bytes.TrimPrefix(value, []byte(" "))
			switch string(name) {
			case "event":
				typ = string(value)
			case "data":
				data = append(data, value...)
				data = append(data, '\n')
			}
		}
		if err := scanner.Err(); err != nil {
			yield(Event{}, err)
			return
		}
		dispatch()
	}
}
