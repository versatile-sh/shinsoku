package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/generate"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace"
)

const generatorsDir = "generators"

var genCommand = command{
	name: "gen", args: "[workspace|<generator>]",
	summary: "Create files from a generator: a new workspace package, or a folder of templates under generators/.",
	about: "shinsoku gen lists the generators. shinsoku gen workspace --name <name> [--type package|app] adds an empty\n" +
		"workspace package. shinsoku gen <generator> [--<prompt> value...] renders generators/<generator>/: its\n" +
		"generator.json names the prompts, each given as a flag; {{ name }} and {{ name | kebab }} are expanded in\n" +
		"paths and in files ending in .tmpl. Nothing is overwritten without --force, and a package.json must land in a workspace folder.",
	options: []option{
		{[]string{"name"}, "<name>", "gen workspace: the package name, for example @acme/ui"},
		{[]string{"type"}, "<package|app>", "gen workspace: the folder kind it goes in (default package)"},
		{[]string{"destination"}, "<dir>", "the folder to write in, relative to the project (default: from the workspace, or the generator's destination)"},
		{[]string{"dry-run"}, "", "print the files that would be written and write nothing"},
		{[]string{"force"}, "", "overwrite files that already exist"},
		cwdOption,
	},
}

func genCmd(_ context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return genList(env, args, stdout, stderr)
	}
	if args[0] == "workspace" {
		return genWorkspace(env, args[1:], stdout)
	}
	return genTemplate(env, args[0], args[1:], stdout)
}

func genList(env Env, args []string, stdout, stderr io.Writer) error {
	o, err := parseGenFlags(args, nil)
	if err != nil {
		return err
	}
	if env, err = env.at(o.cwd); err != nil {
		return err
	}
	if _, err := generatorsFolder(env, ""); err != nil {
		return err
	}
	entries, err := os.ReadDir(path.Join(env.Dir, generatorsDir))
	if err != nil && !errors.Is(err, iofs.ErrNotExist) {
		return err
	}
	fmt.Fprintln(stdout, "workspace  an empty workspace package (built in)")
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if e.Name() == "workspace" {
			fmt.Fprintf(stderr, "shinsoku: %s/workspace is hidden by the built-in workspace generator (fix: rename the folder)\n", generatorsDir)
			continue
		}
		g, closeRoot, err := loadGenerator(env, e.Name())
		switch {
		case errors.Is(err, iofs.ErrNotExist):
		case err != nil:
			fmt.Fprintf(stdout, "%s  (broken: %v)\n", e.Name(), err)
		default:
			closeRoot()
			fmt.Fprintf(stdout, "%s  %s\n", g.Name, g.Description)
		}
	}
	return nil
}

func generatorsFolder(env Env, name string) (string, error) {
	dir := path.Join(env.Dir, generatorsDir)
	for _, p := range []string{dir, path.Join(dir, name)} {
		info, err := os.Lstat(p)
		if err == nil && info.Mode()&iofs.ModeSymlink != 0 {
			return "", badUsage(fmt.Sprintf("%s is a symbolic link, and generators are read only from folders inside the project", p))
		}
	}
	return path.Join(dir, name), nil
}

func loadGenerator(env Env, name string) (generate.Generator, func(), error) {
	dir, err := generatorsFolder(env, name)
	if err != nil {
		return generate.Generator{}, nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return generate.Generator{}, nil, err
	}
	g, err := generate.Load(root.FS(), name)
	if err != nil {
		root.Close()
		return generate.Generator{}, nil, err
	}
	return g, func() { root.Close() }, nil
}

type genOptions struct {
	cwd, destination, name, kind string
	dry, force                   bool
	values                       map[string]string
}

func parseGenFlags(args []string, prompts []generate.Prompt) (genOptions, error) {
	o := genOptions{values: map[string]string{}}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		key, ok := strings.CutPrefix(arg, "--")
		if !ok {
			key, ok = strings.CutPrefix(arg, "-")
		}
		if !ok || key == "" {
			return genOptions{}, badUsage(fmt.Sprintf("%q is not a flag; gen takes the generator name first, then flags (see shinsoku gen --help)", arg))
		}
		key, value, hasValue := strings.Cut(key, "=")
		switch key {
		case "help", "h":
			return genOptions{}, helpError{genCommand}
		case "dry-run", "force":
			on := !hasValue || value == "true"
			if hasValue && value != "true" && value != "false" {
				return genOptions{}, badUsage(fmt.Sprintf("--%s takes true or false, not %q", key, value))
			}
			if key == "force" {
				o.force = on
			} else {
				o.dry = on
			}
			continue
		}
		if !hasValue {
			if i+1 >= len(args) {
				return genOptions{}, badUsage(fmt.Sprintf("--%s needs a value", key))
			}
			i++
			value = args[i]
		}
		switch key {
		case "cwd":
			o.cwd = value
		case "destination":
			o.destination = value
		default:
			if !slices.ContainsFunc(prompts, func(p generate.Prompt) bool { return p.Name == key }) {
				return genOptions{}, badUsage(fmt.Sprintf("unknown flag --%s (see shinsoku gen --help)", key))
			}
			o.values[key] = value
		}
	}
	return o, nil
}

func cwdOf(args []string) string {
	for i, a := range args {
		key := strings.TrimLeft(a, "-")
		if v, ok := strings.CutPrefix(key, "cwd="); ok && a != key {
			return v
		}
		if key == "cwd" && a != key && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

var generatorName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func genTemplate(env Env, name string, args []string, stdout io.Writer) error {
	if !generatorName.MatchString(name) {
		return badUsage(fmt.Sprintf("%q is not a generator name: use letters, digits, ., _ and -", name))
	}
	env, err := env.at(cwdOf(args))
	if err != nil {
		return err
	}
	g, closeRoot, err := loadGenerator(env, name)
	if errors.Is(err, iofs.ErrNotExist) {
		return badUsage(fmt.Sprintf("no generator %q: %s/%s/%s is missing (shinsoku gen lists the generators)", name, generatorsDir, name, generate.Manifest))
	}
	var u usageError
	if errors.As(err, &u) {
		return err
	}
	if err != nil {
		return badUsage(err.Error())
	}
	defer closeRoot()
	o, err := parseGenFlags(args, g.Prompts)
	if err != nil {
		return err
	}
	values, err := g.Values(o.values)
	if err != nil {
		return badUsage(err.Error())
	}
	files, err := g.Render(o.destination, values)
	if err != nil {
		return badUsage(err.Error())
	}
	return writePlan(env, files, o, stdout)
}

var npmName = regexp.MustCompile(`^(@[a-z0-9-~][a-z0-9-._~]*/)?[a-z0-9-~][a-z0-9-._~]*$`)

func genWorkspace(env Env, args []string, stdout io.Writer) error {
	o, err := parseGenFlags(args, []generate.Prompt{{Name: "name"}, {Name: "type"}})
	if err != nil {
		return err
	}
	o.name, o.kind = o.values["name"], o.values["type"]
	if env, err = env.at(o.cwd); err != nil {
		return err
	}
	switch {
	case o.name == "":
		return badUsage("gen workspace needs --name, the package name, for example --name @acme/ui")
	case len(o.name) > 214 || !npmName.MatchString(o.name):
		return badUsage(fmt.Sprintf("--name %q is not a package name: lowercase letters, digits, -, ., _ and ~, with an optional @scope/", o.name))
	}
	if o.kind == "" {
		o.kind = "package"
	}
	if o.kind != "package" && o.kind != "app" {
		return badUsage(fmt.Sprintf("--type %q: use package or app", o.kind))
	}
	layout, ok, err := workspace.ReadLayout(env.Dir)
	if err != nil {
		return err
	}
	if !ok {
		return badUsage(fmt.Sprintf("%s holds no JS workspace: gen workspace needs a package.json with workspaces, or a pnpm-workspace.yaml", env.Dir))
	}
	dest := o.destination
	if dest == "" {
		folder, found := layout.Folder(o.kind)
		if !found {
			return badUsage(fmt.Sprintf("no workspace glob of the form <dir>/* to put a new %s in (globs: %s; fix: --destination <dir>)", o.kind, strings.Join(layout.Globs, ", ")))
		}
		dest = path.Join(folder, path.Base(o.name))
	}
	if dest, err = generate.Clean(dest); err != nil || dest == "." {
		return badUsage(fmt.Sprintf("--destination %q must be a folder inside the project", o.destination))
	}
	if !o.force {
		held, err := holdsFiles(env.Dir, dest)
		if err != nil {
			return err
		}
		if held {
			return badUsage(fmt.Sprintf("%s already holds files (fix: another --name or --destination)", dest))
		}
	}
	files := []generate.File{
		{Path: path.Join(dest, "package.json"), Data: emptyManifest(o.name), Mode: 0o644},
		{Path: path.Join(dest, "README.md"), Data: []byte("# `" + o.name + "`"), Mode: 0o644},
	}
	return writePlan(env, files, o, stdout)
}

func holdsFiles(dir, dest string) (bool, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer root.Close()
	entries, err := iofs.ReadDir(root.FS(), dest)
	return err == nil && len(entries) > 0, nil
}

func emptyManifest(name string) []byte {
	quoted, _ := json.Marshal(name)
	return fmt.Appendf(nil, `{
  "name": %s,
  "version": "0.0.0",
  "private": true,
  "scripts": {
    "dev": "echo 'Add dev script here'",
    "build": "echo 'Add build script here'",
    "test": "echo 'Add test script here'",
    "lint": "echo 'Add lint script here'"
  }
}`, quoted)
}

type newPackage struct{ name, dir string }

func writePlan(env Env, files []generate.File, o genOptions, stdout io.Writer) error {
	pkgs, err := placePackages(env, files)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(env.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if c := generate.Conflicts(root, files, o.force); len(c) > 0 {
		return badUsage(fmt.Sprintf("%v: %s (fix: remove them, choose another destination, or --force for files)", generate.ErrExists, strings.Join(c, ", ")))
	}
	for _, f := range files {
		verb := "create"
		if _, err := root.Lstat(f.Path); err == nil {
			verb = "overwrite"
		}
		fmt.Fprintf(stdout, "%s %s\n", verb, f.Path)
	}
	if o.dry {
		fmt.Fprintln(stdout, "dry run: nothing written")
		return nil
	}
	if err := generate.Write(root, files, o.force); err != nil {
		return err
	}
	if len(pkgs) == 0 {
		return nil
	}
	w, _, err := workspace.Load(env.Dir)
	if err != nil {
		return fmt.Errorf("the files are written, and the workspace no longer loads: %w", err)
	}
	for _, p := range pkgs {
		if !slices.ContainsFunc(w.Packages, func(q port.Package) bool { return q.Name == p.name && q.Dir == p.dir }) {
			return fmt.Errorf("the files are written, and %s at %s is not a workspace package", p.name, p.dir)
		}
		fmt.Fprintf(stdout, "package %s joins the workspace at %s\n", p.name, p.dir)
	}
	return nil
}

func placePackages(env Env, files []generate.File) ([]newPackage, error) {
	var manifests []generate.File
	for _, f := range files {
		if path.Base(f.Path) == "package.json" && path.Dir(f.Path) != "." {
			manifests = append(manifests, f)
		}
	}
	if len(manifests) == 0 {
		return nil, nil
	}
	layout, ok, err := workspace.ReadLayout(env.Dir)
	if err != nil || !ok {
		return nil, err
	}
	w, _, err := workspace.Load(env.Dir)
	if err != nil {
		return nil, err
	}
	out := make([]newPackage, 0, len(manifests))
	for _, f := range manifests {
		var m struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(f.Data, &m); err != nil {
			return nil, badUsage(fmt.Sprintf("%s is not valid JSON: %v", f.Path, err))
		}
		dir := path.Dir(f.Path)
		switch i := slices.IndexFunc(w.Packages, func(q port.Package) bool { return q.Name == m.Name }); {
		case !layout.Covers(dir):
			return nil, badUsage(fmt.Sprintf("%s would not join the workspace: %s matches none of its globs %s (fix: --destination under one of them, or add the folder to the workspaces)", f.Path, dir, strings.Join(layout.Globs, ", ")))
		case m.Name == "":
			return nil, badUsage(fmt.Sprintf("%s has no name, so it would not be a workspace package", f.Path))
		case i >= 0 && w.Packages[i].Dir != dir:
			return nil, badUsage(fmt.Sprintf("the workspace already has a package %s, at %s (fix: another name)", m.Name, w.Packages[i].Dir))
		}
		if slices.ContainsFunc(out, func(p newPackage) bool { return p.name == m.Name }) {
			return nil, badUsage(fmt.Sprintf("the plan writes two packages named %s (fix: give each package.json its own name)", m.Name))
		}
		out = append(out, newPackage{name: m.Name, dir: dir})
	}
	return out, nil
}
