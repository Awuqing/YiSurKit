package codegen

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Awuqing/YiSurKit/server/pkg/httpkit"
)

// Project 只用于显式指定的本机开发项目。请求不能指定项目路径或文件内容。
type Project struct {
	root string
	info fs.FileInfo
}

const (
	kitCommand   = "server/cmd/kit"
	modulePrefix = "kit_generated_"
	moduleSuffix = "_module.go"
)

// 同一进程的安装、扫描和撤回互斥。跨进程依靠独占创建目录和文件防止覆盖。
var projectMu sync.Mutex

var errProject = errors.New("请检查 YiSurKit 系统项目目录及生成文件是否完整")
var errChanged = errors.New("生成文件已被修改或替换，已保留，请手动核对")

// OpenProject 确认前后端入口和 Go 模块名，先解析根目录，避免后续依赖工作目录。
func OpenProject(root string) (*Project, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errProject
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() {
		return nil, errProject
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	p := &Project{root: real, info: info}
	if err = p.check(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Project) check() error {
	mod, err := p.read("server/go.mod")
	if err != nil {
		return err
	}
	first, _, _ := strings.Cut(string(mod), "\n")
	module := strings.TrimSuffix("github.com/Awuqing/YiSurKit/server/pkg/codegen", "/pkg/codegen")
	if fields := strings.Fields(first); len(fields) != 2 || fields[0] != "module" || fields[1] != module {
		return errProject
	}
	for _, name := range []string{kitCommand + "/serve.go", "web/src/Generated.tsx"} {
		if info, err := p.stat(name); err != nil || !info.Mode().IsRegular() {
			return errProject
		}
	}
	return nil
}

func (p *Project) file(name string) string {
	return filepath.Join(p.root, filepath.FromSlash(name))
}

func projectPath(name string) bool {
	return fs.ValidPath(name) && filepath.IsLocal(name) && !strings.ContainsAny(name, "\\:")
}

// 每次都从已确认的项目根目录逐级检查，拒绝中间目录和末级文件的符号链接。
func (p *Project) stat(name string) (fs.FileInfo, error) {
	if !projectPath(name) {
		return nil, errProject
	}
	cur := p.root
	info, err := os.Lstat(cur)
	if err != nil || !os.SameFile(info, p.info) {
		return nil, errProject
	}
	for _, part := range strings.Split(name, "/") {
		if !info.IsDir() {
			return nil, errProject
		}
		cur = filepath.Join(cur, part)
		info, err = os.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return nil, errProject
		}
	}
	return info, nil
}

func (p *Project) read(name string) ([]byte, error) {
	const limit = 1 << 20
	info, err := p.stat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errProject
	}
	f, err := os.Open(p.file(name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errProject
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return nil, errProject
	}
	return data, nil
}

func registration(name string) string {
	return kitCommand + "/" + modulePrefix + name + moduleSuffix
}

// 文件清单始终由服务端重新生成。注册文件最后发布，也是重启扫描的入口。
func projectFiles(spec Spec) ([]SourceFile, error) {
	preview, err := Preview(spec)
	if err != nil {
		return nil, err
	}
	var entry SourceFile
	files := make([]SourceFile, 0, len(preview.Files))
	for _, f := range preview.Files {
		if !projectPath(f.Path) {
			return nil, errProject
		}
		switch {
		case f.Path == registration(spec.Name) && entry.Path == "":
			entry = f
		case path.Dir(f.Path) == "server/generated/"+spec.Name || path.Dir(f.Path) == "web/src/generated/"+spec.Name:
			files = append(files, f)
		default:
			return nil, errProject
		}
	}
	if entry.Content == "" {
		return nil, errProject
	}
	return append(files, entry), nil
}

type createdFile struct {
	SourceFile
	info fs.FileInfo
}

// Install 不合并已有模块。数据库写入失败时，调用方可撤回这次安装。
func (p *Project) Install(spec Spec) (func() error, error) {
	files, err := projectFiles(spec)
	if err != nil {
		return nil, err
	}
	return p.installFiles(spec.Name, registration(spec.Name), []string{"server/generated", "web/src/generated"}, files)
}

func (p *Project) installFiles(name, entry string, bases []string, files []SourceFile) (func() error, error) {
	var err error
	projectMu.Lock()
	defer projectMu.Unlock()
	if err = p.check(); err != nil {
		return nil, err
	}
	if _, err = os.Lstat(p.file(entry)); !errors.Is(err, fs.ErrNotExist) {
		if err == nil {
			return nil, fs.ErrExist
		}
		return nil, err
	}
	var created []createdFile
	fail := func(err error) (func() error, error) {
		return nil, errors.Join(err, p.undo(created))
	}
	for _, base := range bases {
		for _, dir := range []string{base, base + "/" + name} {
			if _, err := p.stat(path.Dir(dir)); err != nil {
				return fail(err)
			}
			err := os.Mkdir(p.file(dir), 0755)
			if err != nil && (dir != base || !errors.Is(err, fs.ErrExist)) {
				return fail(err)
			}
			info, check := p.stat(dir)
			if check != nil || !info.IsDir() {
				return fail(errProject)
			}
			if err == nil {
				created = append(created, createdFile{SourceFile{Path: dir}, info})
			}
		}
	}
	for _, file := range files {
		info, err := p.create(file)
		if info != nil {
			created = append(created, createdFile{file, info})
		}
		if err != nil {
			return fail(err)
		}
	}
	return sync.OnceValue(func() error {
		projectMu.Lock()
		defer projectMu.Unlock()
		return p.undo(created)
	}), nil
}

func (p *Project) create(file SourceFile) (published fs.FileInfo, err error) {
	dir := path.Dir(file.Path)
	parent, err := p.stat(dir)
	if err != nil || !parent.IsDir() {
		return nil, errProject
	}
	f, err := os.CreateTemp(p.file(dir), ".kit-*")
	if err != nil {
		return nil, err
	}
	_, writeErr := f.WriteString(file.Content)
	info, statErr := f.Stat()
	closeErr := f.Close()
	tmp := dir + "/" + filepath.Base(f.Name())
	if statErr == nil {
		// 若发布成功但清理临时文件失败，仍将已发布的文件纳入撤回清单。
		defer func() { err = errors.Join(err, p.remove(tmp, info)) }()
	}
	if err := errors.Join(writeErr, statErr, closeErr); err != nil {
		return nil, err
	}
	if now, err := p.stat(dir); err != nil || !os.SameFile(parent, now) {
		return nil, errProject
	}
	current, err := p.stat(tmp)
	if err != nil || !os.SameFile(info, current) {
		return nil, errChanged
	}
	info = current
	// 同目录硬链接只发布完整文件，不会替换刚好被其他进程占用的路径。
	if err := os.Link(f.Name(), p.file(file.Path)); err != nil {
		return nil, err
	}
	return info, nil
}

// 读取内容和删除之间文件也可能被编辑器替换，删除前再核对一次身份。
func (p *Project) remove(name string, original fs.FileInfo) error {
	current, err := p.stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !os.SameFile(current, original) || current.Mode() != original.Mode() ||
		current.Size() != original.Size() || !current.ModTime().Equal(original.ModTime()) {
		return errChanged
	}
	return os.Remove(p.file(name))
}

func (p *Project) undo(created []createdFile) error {
	var result error
	for i := len(created) - 1; i >= 0; i-- {
		f := created[i]
		info, err := p.stat(f.Path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !os.SameFile(info, f.info) || info.Mode() != f.info.Mode() {
			result = errors.Join(result, errChanged)
			continue
		}
		if info.IsDir() {
			entries, err := os.ReadDir(p.file(f.Path))
			if err != nil || len(entries) != 0 {
				result = errors.Join(result, err)
				continue
			}
		} else if data, err := p.read(f.Path); err != nil || !info.ModTime().Equal(f.info.ModTime()) || string(data) != f.Content {
			result = errors.Join(result, errChanged)
			continue
		}
		result = errors.Join(result, p.remove(f.Path, info))
	}
	return result
}

// Modules 只读取带注册文件的完整模块，允许项目开发者继续编辑前后端业务代码。
func (p *Project) Modules() ([]Spec, error) {
	projectMu.Lock()
	defer projectMu.Unlock()
	if err := p.check(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(p.file(kitCommand))
	if err != nil {
		return nil, err
	}
	var modules []Spec
	for _, e := range entries {
		name, prefix := strings.CutPrefix(e.Name(), modulePrefix)
		name, suffix := strings.CutSuffix(name, moduleSuffix)
		if !prefix || !suffix || !validModule(name) {
			continue
		}
		data, err := p.read("server/generated/" + name + "/spec.json")
		if err != nil {
			return nil, err
		}
		var spec Spec
		if httpkit.StrictJSON(data, &spec) != nil || spec.Name != name {
			return nil, errProject
		}
		files, err := projectFiles(spec)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if info, err := p.stat(f.Path); err != nil || !info.Mode().IsRegular() {
				if errors.Is(err, fs.ErrNotExist) && optionalSource(f.Path) {
					continue
				}
				return nil, errProject
			}
		}
		entry := files[len(files)-1]
		content, err := p.read(entry.Path)
		if err != nil || strings.ReplaceAll(string(content), "\r\n", "\n") != entry.Content {
			return nil, errProject
		}
		modules = append(modules, spec)
	}
	return modules, nil
}
