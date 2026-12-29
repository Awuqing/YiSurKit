package openapi

import (
	"strings"
	"testing"
)

func TestCompatibilityIssues(t *testing.T) {
	const source = `{"openapi":"3.1.0","paths":{"/v1/tree":{"put":{"operationId":"Save","x-permission":"edit","parameters":[{"in":"query","name":"sort","schema":{"type":"string"}}],"requestBody":{"required":true,"content":{"application/json":{"schema":{"$ref":"#/components/schemas/Update"}}}},"responses":{"200":{"content":{"application/json":{"schema":{"$ref":"#/components/schemas/Node"}}}}}}}},"components":{"schemas":{"Update":{"type":"object","properties":{"value":{"type":"integer"}}},"Node":{"type":"object","required":["name"],"properties":{"name":{"type":"string"},"children":{"type":"array","items":{"$ref":"#/components/schemas/Node"}}}}}}}`
	for _, tc := range []struct{ before, after, want string }{
		{"", "", ""},
		{`"value":`, `"extra":{"type":"string"},"value":`, ""},
		{`"/v1/tree"`, `"/v2/tree"`, "接口已移除"},
		{`"edit"`, `"view"`, "访问权限变更"},
		{`"sort"`, `"sort","required":true`, "新增必填参数"},
		{`"value":`, `"label":`, "字段已移除"},
		{`"Update":{"type"`, `"Update":{"required":["value"],"type"`, "新增必填字段"},
		{`"required":["name"],`, "", "响应可能缺少此字段"},
		{`"type":"integer"`, `"type":"string"`, "type 变更"},
		{`"type":"array"`, `"type":"array","maxItems":20`, "maxItems 变更"},
		{`"#/components/schemas/Node"`, `"https://example.invalid"`, "模型引用无效"},
	} {
		changes, err := CompatibilityIssues([]byte(source), []byte(strings.Replace(source, tc.before, tc.after, 1)))
		if err != nil || (len(changes) == 0) != (tc.want == "") || !strings.Contains(strings.Join(changes, " "), tc.want) {
			t.Errorf("%q: %v %v", tc.want, changes, err)
		}
	}
	for _, bad := range []string{"null", "{}", `{"openapi":"3.1.0","paths":{}}`, "["} {
		if _, err := CompatibilityIssues([]byte(bad), []byte(source)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
