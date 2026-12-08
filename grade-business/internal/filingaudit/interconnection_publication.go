package filingaudit

// pairedInterconnectionScopes 用途 从有双边原件的通过回执恢复同对象的整件检查范围。
// 参数 checks、owners 为已核回执与本批已识别的对象归属。
// 返回值 能结清通用待核占位的材料范围和范围键，独立格位键不在其中。
func pairedInterconnectionScopes(checks []AuditSubcheck, owners objectEvidenceIndex) map[materialKey]map[string]bool {
	var settled map[materialKey]map[string]bool
	for _, check := range checks {
		if check.RuleID != "business_description" || check.Key != interconnectionConsistencyField ||
			check.Status != "checked" || check.partial || !publicationEvidenceHasOneOwner(owners, check.Evidence) {
			continue
		}
		materials := make(map[materialKey]string, 2)
		for _, ref := range check.Evidence {
			material := ref.materialKey()
			owner := owners.byMaterial[material]
			if owner != "" && owner != ambiguousObjectOwner && hasPhysicalReviewLocation(ref) && ref.HasDirectQuote() {
				doc := Document{AttachmentID: ref.AttachmentID, FileName: ref.FileName, ScopeID: ref.ScopeID}
				materials[material] = fieldSubcheckScope(doc, "")
			}
		}
		if len(materials) != 2 {
			continue
		}
		if settled == nil {
			settled = make(map[materialKey]map[string]bool)
		}
		for material := range materials {
			if settled[material] == nil {
				settled[material] = make(map[string]bool, 2)
			}
			for _, scope := range materials {
				settled[material][scope] = true
			}
		}
	}
	return settled
}
