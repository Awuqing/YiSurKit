package codegen

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
)

// FileDelta 的内容只来自两份固定模板。磁盘上的手写区和被编辑的文件从不回传。
type FileDelta struct {
	Path      string `json:"path"`
	State     string `json:"state"`
	Required  bool   `json:"required"`
	Protected bool   `json:"protected"`
	Before    string `json:"before,omitempty"`
	After     string `json:"after,omitempty"`
}
type ModuleDiff struct {
	Spec        Spec        `json:"spec"`
	Fingerprint string      `json:"fingerprint"`
	Files       []FileDelta `json:"files"`
}
type sourceEdit struct {
	FileDelta
	prior, merged string
	info          fs.FileInfo
}

func (p *Project) model(name string) (Spec, error) {
	var spec Spec
	if !validModule(name) || p.check() != nil {
		return spec, errProject
	}
	data, e := p.read("server/generated/" + name + "/spec.json")
	if e != nil || httpkit.StrictJSON(data, &spec) != nil || spec.Name != name || Validate(spec) != nil {
		return spec, errProject
	}
	reg, e := p.read(registration(name))
	expected, err := render("module.go", describe(spec))
	if e != nil || err != nil || strings.ReplaceAll(string(reg), "\r\n", "\n") != expected {
		return spec, errProject
	}
	return spec, nil
}

func (p *Project) Model(name string) (Spec, error) {
	projectMu.Lock()
	defer projectMu.Unlock()
	return p.model(name)
}

// 只允许文件末尾唯一成对的标记，中间内容逐字节保留。无标记的旧版模板可安全升级。
func mergeSource(raw, old, next string) (string, bool, bool) {
	eol := "\n"
	if strings.Contains(raw, "\r\n") {
		eol = "\r\n"
	}
	normalize := func(v string) string { return strings.ReplaceAll(v, "\r\n", "\n") }
	emit := func(v string) string { return strings.ReplaceAll(v, "\n", eol) }
	if normalize(raw) == old {
		return emit(next), false, true
	}
	if !strings.HasSuffix(old, keepBlock) || !strings.HasSuffix(next, keepBlock) {
		return "", false, false
	}
	if normalize(raw) == strings.TrimSuffix(old, keepBlock) {
		return emit(next), false, true
	}
	start, end := emit(keepStart), emit(keepEnd)
	prefix := strings.TrimSuffix(old, keepBlock)
	if strings.Count(raw, start) != 1 || strings.Count(raw, end) != 1 || !strings.HasSuffix(raw, end) {
		return "", false, false
	}
	header, body, _ := strings.Cut(raw, start)
	if normalize(header) != prefix {
		return "", false, false
	}
	return emit(strings.TrimSuffix(next, keepBlock)) + start + body, true, true
}

// 旧版接口文档没有增量和关联参数。只认可按旧定义完整渲染的文件，磁盘上
// 任何额外的编辑仍走冲突流程，不把本地 JSON 当作可信模板。
func previousContract(spec Spec) (string, error) {
	doc, err := contract(describe(spec))
	if err != nil {
		return "", err
	}
	schema, _ := doc.Schemas["Spec"].(object)
	properties, _ := schema["properties"].(object)
	for _, k := range []string{"relations", "baseFields", "note"} {
		delete(properties, k)
	}
	data, err := doc.Encode()
	return string(data), err
}

func (p *Project) compare(next Spec) (ModuleDiff, []sourceEdit, error) {
	var out ModuleDiff
	prior, e := p.model(next.Name)
	if e != nil {
		return out, nil, e
	}
	next, e = Align(prior, next)
	if e != nil {
		return out, nil, e
	}
	before, e := projectFiles(prior)
	if e != nil {
		return out, nil, e
	}
	after, e := projectFiles(next)
	if e != nil || len(before) != len(after) {
		return out, nil, errProject
	}
	digest := sha256.New()
	edits := make([]sourceEdit, 0, len(before))
	for i, prev := range before {
		file := after[i]
		if prev.Path != file.Path {
			return out, nil, errProject
		}
		edit := sourceEdit{FileDelta: FileDelta{Path: prev.Path, State: "unchanged"}}
		info, statErr := p.stat(prev.Path)
		if errors.Is(statErr, fs.ErrNotExist) && optionalSource(prev.Path) {
			edit.State, edit.merged = "add", file.Content
		} else {
			if statErr != nil || !info.Mode().IsRegular() {
				return out, nil, errProject
			}
			raw, e := p.read(prev.Path)
			if e != nil {
				return out, nil, e
			}
			edit.info, edit.prior = info, string(raw)
			if path.Base(file.Path) == "openapi.json" && prior.BaseFields == 0 && prior.Note == "" && len(prior.Relations) == 0 {
				expected := strings.ReplaceAll(edit.prior, "\r\n", "\n")
				if expected != prev.Content {
					if old, err := previousContract(prior); err == nil && old == expected {
						prev.Content = old
					}
				}
			}
			var match bool
			edit.merged, edit.Protected, match = mergeSource(edit.prior, prev.Content, file.Content)
			switch {
			case !match && prev.Content != file.Content:
				edit.State = "conflict"
			case !match:
				edit.State = "manual"
			case edit.merged != edit.prior:
				edit.State = "change"
			}
		}
		// 变更模型时，模型、运行时代码、编译依赖与迁移是一个单元。文档与独立测试可单选。
		if edit.State == "change" || edit.State == "conflict" {
			edit.Required = prev.Content != file.Content && !strings.HasSuffix(file.Path, "/README.md") && !optionalSource(file.Path)
			edit.Before = prev.Content
			if edit.prior == strings.TrimSuffix(prev.Content, keepBlock) {
				edit.Before = edit.prior
			}
		}
		if edit.State == "change" || edit.State == "add" || edit.State == "conflict" {
			edit.After = file.Content
		}
		fingerprint, _ := json.Marshal([]any{prev.Path, sha256.Sum256([]byte(edit.prior)), sha256.Sum256([]byte(file.Content)), edit.State})
		digest.Write(fingerprint)
		out.Files = append(out.Files, edit.FileDelta)
		edits = append(edits, edit)
	}
	out.Spec = next
	out.Fingerprint = hex.EncodeToString(digest.Sum(nil))
	return out, edits, nil
}
func (p *Project) Compare(next Spec) (ModuleDiff, error) {
	projectMu.Lock()
	defer projectMu.Unlock()
	diff, _, err := p.compare(next)
	return diff, err
}

// moveSource 将旧文件先移到同目录私有临时文件，核对后再发布。新文件始终用
// 独占创建，遇到编辑器并发替换时保留用户版本和备份，不直接覆盖已有路径。
type movedSource struct {
	original string
	backup   createdFile
}

func (p *Project) moveSource(edit sourceEdit) (movedSource, error) {
	dir := path.Dir(edit.Path)
	info, e := p.stat(edit.Path)
	if e != nil || !os.SameFile(info, edit.info) || info.Mode() != edit.info.Mode() {
		return movedSource{}, errChanged
	}
	temp, e := os.CreateTemp(p.file(dir), ".kit-previous-*")
	if e != nil {
		return movedSource{}, e
	}
	name := dir + "/" + filepath.Base(temp.Name())
	tempInfo, statErr := temp.Stat()
	closeErr := temp.Close()
	if e = errors.Join(statErr, closeErr); e != nil {
		return movedSource{}, e
	}
	if e = os.Rename(p.file(edit.Path), temp.Name()); e != nil {
		return movedSource{}, errors.Join(e, p.remove(name, tempInfo))
	}
	moved := movedSource{original: edit.Path, backup: createdFile{SourceFile: SourceFile{Path: name, Content: edit.prior}, info: info}}
	newInfo, e := p.stat(name)
	raw, readErr := p.read(name)
	if e != nil || readErr != nil || !os.SameFile(newInfo, info) || string(raw) != edit.prior {
		if os.Link(p.file(name), p.file(edit.Path)) == nil && newInfo != nil {
			_ = p.remove(name, newInfo)
		}
		return movedSource{}, errChanged
	}
	return moved, nil
}

func (p *Project) finishSources(created []createdFile, moved []movedSource, commit bool) error {
	var result error
	if !commit {
		result = p.undo(created)
	}
	for i := len(moved) - 1; i >= 0; i-- {
		m := moved[i]
		prior := m.backup
		bytes, e := p.read(prior.Path)
		if e != nil || string(bytes) != prior.Content {
			result = errors.Join(result, errChanged)
			continue
		}
		if !commit {
			if e = os.Link(p.file(prior.Path), p.file(m.original)); e != nil {
				result = errors.Join(result, e)
				continue
			}
		}
		result = errors.Join(result, p.remove(prior.Path, prior.info))
	}
	return result
}

// Revise 根据服务端刚复核的文件清单增量发布。调用方在数据库提交后调用 finish(true)，
// 失败时调用 finish(false) 恢复旧文件。不会执行客户端文本或接受任意输出路径。
func (p *Project) Revise(next Spec, fingerprint string, paths []string) (ModuleDiff, func(bool) error, error) {
	projectMu.Lock()
	defer projectMu.Unlock()
	diff, edits, e := p.compare(next)
	if e != nil {
		return diff, nil, e
	}
	if fingerprint == "" || diff.Fingerprint != fingerprint {
		return diff, nil, errChanged
	}
	if len(paths) == 0 || len(paths) > len(edits) {
		return diff, nil, invalid("invalid_files", "paths", "请选择要更新的文件")
	}
	selected := map[string]bool{}
	for _, file := range paths {
		if selected[file] || !projectPath(file) {
			return diff, nil, errChanged
		}
		selected[file] = true
	}
	var todo []sourceEdit
	for _, edit := range edits {
		if !selected[edit.Path] {
			if edit.Required {
				return diff, nil, invalid("missing_file", "paths", "请同时更新模型涉及的必选文件")
			}
			continue
		}
		if edit.State != "change" && edit.State != "add" {
			return diff, nil, errChanged
		}
		todo = append(todo, edit)
	}
	if len(todo) != len(paths) {
		return diff, nil, errChanged
	}
	finish, err := p.publishEdits(todo)
	return diff, finish, err
}

// publishEdits 在持有 projectMu 的情况下发布完整文件，返回的函数在事务结束后执行。
func (p *Project) publishEdits(todo []sourceEdit) (func(bool) error, error) {
	var created []createdFile
	var moved []movedSource
	abort := func(err error) (func(bool) error, error) {
		return nil, errors.Join(err, p.finishSources(created, moved, false))
	}
	for _, edit := range todo {
		if edit.info != nil {
			saved, e := p.moveSource(edit)
			if e != nil {
				return abort(e)
			}
			moved = append(moved, saved)
		}
		file := SourceFile{Path: edit.Path, Content: edit.merged}
		info, e := p.create(file)
		if info != nil {
			created = append(created, createdFile{SourceFile: file, info: info})
		}
		if e != nil {
			return abort(e)
		}
	}
	var once sync.Once
	var final error
	finish := func(commit bool) error {
		once.Do(func() {
			projectMu.Lock()
			defer projectMu.Unlock()
			final = p.finishSources(created, moved, commit)
		})
		return final
	}
	return finish, nil
}
