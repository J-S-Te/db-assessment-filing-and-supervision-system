package filingaudit

import (
	"fmt"
	"testing"
)

func BenchmarkPrepareAISourcesScaling(b *testing.B) {
	for _, size := range []int{500, 1000, 2000, 4000, 8000} {
		doc := auditFixture(report, "报告.docx", benchmarkLines(size)...)
		b.Run(fmt.Sprintf("lines-%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				prepareAISources(doc)
			}
		})
	}
}

func BenchmarkPlanAuditSubchecksScaling(b *testing.B) {
	for _, size := range []int{500, 1000, 2000, 4000} {
		docs := []Document{auditFixture(form, "备案表.docx", benchmarkLines(size)...),
			auditFixture(report, "报告.docx", benchmarkLines(size)...)}
		b.Run(fmt.Sprintf("lines-%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				PlanAuditSubchecks(docs, Unit{})
			}
		})
	}
}
