package dashboard

import (
	"context"
	"maps"
	"slices"

	"grade-business/internal/access"
	"grade-business/internal/geoarea"
)

var dashboardDistrictNames = geoarea.QuzhouAreas()

type districtScope struct {
	aliases     map[string]string
	requireUnit bool
}

// resolveDistrictScope 从服务端会话收窄驾驶舱范围并标准化区划名称。
// 参数 ctx 为带认证身份的请求上下文，requested 为指定区县，nil 表示账号的完整范围。
// 返回值 显示区划、查询范围及是否允许读取。
func resolveDistrictScope(ctx context.Context, requested *string) (*string, districtScope, bool) {
	areas := access.RegulatorAreaNames(ctx)
	if areas == nil {
		var scope districtScope
		if requested != nil {
			code := geoarea.QuzhouAreaCode(*requested)
			if name, known := dashboardDistrictNames[code]; known {
				scope.aliases = map[string]string{code: name, name: name}
				return &name, scope, true
			}
			scope.aliases = map[string]string{*requested: *requested}
		}
		return requested, scope, true
	}

	scope := districtScope{aliases: make(map[string]string), requireUnit: true}
	for code, name := range areas {
		if requested != nil && *requested != code && *requested != name {
			continue
		}
		scope.aliases[code], scope.aliases[name] = name, name
	}
	if len(scope.aliases) == 2 {
		for _, name := range scope.aliases {
			return &name, scope, true
		}
	}
	return nil, scope, requested == nil && len(scope.aliases) > 0
}

// districtOptions 返回当前账号可选择的区县，包含尚无统计记录的区县。
// 参数 rows 为同一账号可见的排行，用于保留全域管理员已有的非默认区县。
// 返回值 去重并排序的区县名称。
func (scope districtScope) districtOptions(rows []districtRisk) []string {
	names := make(map[string]struct{})
	if scope.aliases != nil {
		for _, name := range scope.aliases {
			names[name] = struct{}{}
		}
		return slices.Sorted(maps.Keys(names))
	}
	for code, name := range dashboardDistrictNames {
		if code != geoarea.QuzhouCityCode {
			names[name] = struct{}{}
		}
	}
	for _, row := range rows {
		names[row.District] = struct{}{}
	}
	return slices.Sorted(maps.Keys(names))
}
