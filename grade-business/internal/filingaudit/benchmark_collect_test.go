package filingaudit

import (
	"fmt"
	"testing"
)

func BenchmarkCollectFormLines(b *testing.B) {
	for _, size := range []int{400, 1200} {
		doc := auditFixture(form, "采集.docx", benchmarkLines(size)...)
		b.Run(fmt.Sprintf("lines-%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				_ = collect([]Document{doc})
			}
		})
	}
}
