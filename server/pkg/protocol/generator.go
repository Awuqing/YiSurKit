package protocol

import "github.com/Awuqing/YiSurKit/server/pkg/codegen"

type GeneratorSource struct {
	Spec     Spec `json:"spec"`
	Compiled bool `json:"compiled"`
}
type GeneratorRevision struct {
	Spec        Spec          `json:"spec"`
	Fingerprint string        `json:"fingerprint"`
	Paths       []string      `json:"paths"`
	Grants      []ModuleGrant `json:"grants,omitempty"`
}
type ModuleDiff = codegen.ModuleDiff
type GeneratorEvent struct {
	Spec      Spec          `json:"spec"`
	Revision  int64         `json:"revision"`
	Action    string        `json:"action"`
	Paths     []string      `json:"paths"`
	Grants    []ModuleGrant `json:"grants,omitempty"`
	CreatedAt int64         `json:"createdAt"`
}
type GeneratorHistory struct {
	Items []GeneratorEvent `json:"items"`
	Total int              `json:"total"`
}
type GeneratorArgument struct {
	Constant bool   `json:"constant,omitempty"`
	Key      string `json:"key"`
	Value    string `json:"value"`
}
type GeneratorPattern struct {
	Key       string              `json:"key"`
	Title     string              `json:"title"`
	Category  string              `json:"category"`
	Spec      Spec                `json:"spec"`
	Body      string              `json:"body,omitempty"`
	Arguments []GeneratorArgument `json:"arguments,omitempty"`
	Revision  int64               `json:"revision"`
}
type GeneratorPatterns struct {
	Items []GeneratorPattern `json:"items"`
}
type GeneratorCompose struct {
	Revision  int64               `json:"revision"`
	Name      string              `json:"name"`
	Title     string              `json:"title"`
	Arguments []GeneratorArgument `json:"arguments,omitempty"`
}

type GeneratorDialectRequest struct {
	Driver string `json:"driver"`
	Spec   Spec   `json:"spec"`
}
type SourceFile = codegen.SourceFile
