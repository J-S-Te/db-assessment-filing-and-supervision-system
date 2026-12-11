package filingaudit

func topologyOCRFollowupFixture() (Document, Image) {
	doc, image := topologyRefocusInput()
	doc.ScopeID = "合订报告中的本系统"
	doc.Lines = []Line{
		{Location: "第 10 段", Text: "网络拓扑描述"},
		{Location: "第 12 段", Text: "核心区部署防火墙 FW-01，型号 USG-6300。"},
	}
	doc.LocalTopologyText = []TopologyText{{Location: image.Location, Text: "FW-01 USG-6000 核心区"}}
	return doc, image
}
