// Package generate renders a generator, a folder of templates, into files of a project, and writes them without
// overwriting anything unless asked.
package generate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Manifest is the file that marks a folder as a generator.
const Manifest = "generator.json"

// Suffix marks a template whose content is rendered; the suffix is dropped from the file it writes.
const Suffix = ".tmpl"

// Prompt is one value a generator asks for, given on the command line as --<Name>; Default fills it when absent.
type Prompt struct {
	Name     string `json:"name"`
	Message  string `json:"message"`
	Default  string `json:"default"`
	Required bool   `json:"required"`
}

// Generator is one folder of templates: what it says it makes, where it writes and the prompts it asks.
type Generator struct {
	Name        string
	Description string
	Destination string
	Prompts     []Prompt
	fsys        iofs.FS
}

// File is one rendered file: its slash-separated path under the project root, its bytes and its permission bits.
type File struct {
	Path string
	Data []byte
	Mode iofs.FileMode
}

// Reserved are the flag names a prompt may not take, because gen reads them itself.
var Reserved = []string{"cwd", "destination", "dry-run", "force", "help", "h"}

var promptName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

// Load reads the generator in the folder fsys, named name; it fails on unknown keys and bad prompt names.
func Load(fsys iofs.FS, name string) (Generator, error) {
	data, err := iofs.ReadFile(fsys, Manifest)
	if err != nil {
		return Generator{}, fmt.Errorf("generator %s: %w", name, err)
	}
	var m struct {
		Description string   `json:"description"`
		Destination string   `json:"destination"`
		Prompts     []Prompt `json:"prompts"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return Generator{}, fmt.Errorf("generator %s: %s: %w (it takes description, destination and prompts of name, message, default and required)", name, Manifest, err)
	}
	seen := map[string]bool{}
	for _, p := range m.Prompts {
		switch {
		case !promptName.MatchString(p.Name):
			return Generator{}, fmt.Errorf("generator %s: prompt %q: a name is a letter, then letters, digits or _", name, p.Name)
		case slices.Contains(Reserved, p.Name):
			return Generator{}, fmt.Errorf("generator %s: prompt %q is a flag of gen (fix: rename it)", name, p.Name)
		case seen[p.Name]:
			return Generator{}, fmt.Errorf("generator %s: prompt %q is listed twice", name, p.Name)
		}
		seen[p.Name] = true
	}
	return Generator{Name: name, Description: m.Description, Destination: m.Destination, Prompts: m.Prompts, fsys: fsys}, nil
}

// Values completes the values given on the command line with the defaults; a missing required prompt and an
// unknown value are errors that name the flag.
func (g Generator) Values(given map[string]string) (map[string]string, error) {
	for k := range given {
		if !slices.ContainsFunc(g.Prompts, func(p Prompt) bool { return p.Name == k }) {
			return nil, fmt.Errorf("generator %s has no prompt %q (its prompts: %s)", g.Name, k, strings.Join(g.names(), ", "))
		}
	}
	out := map[string]string{}
	var missing []string
	for _, p := range g.Prompts {
		v, ok := given[p.Name]
		switch {
		case ok:
			out[p.Name] = v
		case p.Default != "":
			out[p.Name] = p.Default
		case p.Required:
			missing = append(missing, "--"+p.Name+" ("+strings.TrimSpace(p.Message)+")")
		default:
			out[p.Name] = ""
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("generator %s needs %s", g.Name, strings.Join(missing, ", "))
	}
	return out, nil
}

func (g Generator) names() []string {
	if len(g.Prompts) == 0 {
		return []string{"none"}
	}
	out := make([]string, len(g.Prompts))
	for i, p := range g.Prompts {
		out[i] = "--" + p.Name
	}
	return out
}

// Render renders every file of the generator under dest, which is expanded first when it is empty; every path is
// expanded, and only files ending in .tmpl have their content expanded.
func (g Generator) Render(dest string, values map[string]string) ([]File, error) {
	if dest == "" {
		var err error
		if dest, err = execute("destination", g.Destination, values); err != nil {
			return nil, err
		}
	}
	dest, err := Clean(dest)
	if err != nil {
		return nil, fmt.Errorf("destination: %w", err)
	}
	var files []File
	err = iofs.WalkDir(g.fsys, ".", func(name string, d iofs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || name == Manifest {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("generator %s: %s is not a regular file", g.Name, name)
		}
		f, err := g.render(name, values)
		if err != nil {
			return err
		}
		f.Path = path.Join(dest, f.Path)
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	for i := 1; i < len(files); i++ {
		if files[i].Path == files[i-1].Path {
			return nil, fmt.Errorf("generator %s: two templates render to %s", g.Name, files[i].Path)
		}
	}
	return files, nil
}

func (g Generator) render(name string, values map[string]string) (File, error) {
	info, err := iofs.Stat(g.fsys, name)
	if err != nil {
		return File{}, err
	}
	data, err := iofs.ReadFile(g.fsys, name)
	if err != nil {
		return File{}, err
	}
	rendered, err := execute(name, name, values)
	if err != nil {
		return File{}, err
	}
	if body, ok := strings.CutSuffix(rendered, Suffix); ok {
		rendered = body
		text, err := execute(name, string(data), values)
		if err != nil {
			return File{}, err
		}
		data = []byte(text)
	}
	clean, err := Clean(rendered)
	if err != nil || clean == "." {
		return File{}, fmt.Errorf("generator %s: %s renders to the path %q, which is not a file inside the destination", g.Name, name, rendered)
	}
	return File{Path: clean, Data: data, Mode: info.Mode().Perm()}, nil
}

func execute(name, text string, values map[string]string) (string, error) {
	out, err := Expand(text, values)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return out, nil
}

// Clean returns p as a clean slash-separated path inside the project, or an error for an absolute path or one with ..
func Clean(p string) (string, error) {
	if p == "" {
		return ".", nil
	}
	if path.IsAbs(p) || strings.Contains(p, `\`) {
		return "", fmt.Errorf("%q is not a relative slash-separated path", p)
	}
	if slices.Contains(strings.Split(p, "/"), "..") {
		return "", fmt.Errorf("%q leaves the project through a .. segment", p)
	}
	return path.Clean(p), nil
}

// ErrExists is returned when the plan conflicts with what is on disk: a file there without force, a folder where a
// file goes, or a file where a folder goes.
var ErrExists = errors.New("file exists")

// Conflicts lists, for each planned file that cannot be written as planned, its path and why; force allows only
// replacing a regular file or link.
func Conflicts(root *os.Root, files []File, force bool) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range files {
		for dir := path.Dir(f.Path); dir != "." && !seen[dir]; dir = path.Dir(dir) {
			seen[dir] = true
			info, err := root.Stat(dir)
			switch {
			case errors.Is(err, iofs.ErrNotExist):
			case err != nil:
				out = append(out, fmt.Sprintf("%s (%v)", dir, err))
			case !info.IsDir():
				out = append(out, dir+" (a file where a folder goes)")
			}
		}
		info, err := root.Lstat(f.Path)
		switch {
		case errors.Is(err, iofs.ErrNotExist):
		case err != nil:
			out = append(out, fmt.Sprintf("%s (%v)", f.Path, err))
		case info.IsDir():
			out = append(out, f.Path+" (a folder where a file goes)")
		case !force:
			out = append(out, f.Path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Write writes files under root, creating the folders. It checks the whole plan first and writes nothing when
// Conflicts finds one; every path goes through root, so nothing lands outside it.
func Write(root *os.Root, files []File, force bool) error {
	if c := Conflicts(root, files, force); len(c) > 0 {
		return fmt.Errorf("%w: %s (fix: remove them, choose another destination, or --force for files)", ErrExists, strings.Join(c, ", "))
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if !force {
		flags |= os.O_EXCL
	}
	for _, f := range files {
		if dir := path.Dir(f.Path); dir != "." {
			if err := root.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		out, err := root.OpenFile(f.Path, flags, f.Mode|0o200)
		if err != nil {
			return err
		}
		_, werr := out.Write(f.Data)
		if cerr := out.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return werr
		}
	}
	return nil
}
