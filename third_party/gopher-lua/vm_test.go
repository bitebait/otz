package lua

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkTableLiteral(b *testing.B) {
	for _, fields := range []int{4, 128, 4096} {
		for _, hash := range []bool{false, true} {
			b.Run(fmt.Sprintf("fields=%d/hash=%t", fields, hash), func(b *testing.B) {
				var body strings.Builder
				body.WriteString("return {")
				for i := 0; i < fields; i++ {
					if hash {
						fmt.Fprintf(&body, "x%d=", i)
					}
					body.WriteString("true,")
				}
				body.WriteString("}")
				state := NewState()
				defer state.Close()
				fn, err := state.Load(strings.NewReader(body.String()), "literal.lua")
				if err != nil {
					b.Fatal(err)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					state.Push(fn)
					if err := state.PCall(0, 1, nil); err != nil {
						b.Fatal(err)
					}
					state.Pop(1)
				}
			})
		}
	}
}
