package app

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/cache/remote"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/tui/term"
)

const (
	credentialsFile = "auth.json"
	linkFile        = ".shinsoku/remote.json"
	maxToken        = 16 << 10
)

var apiOption = option{[]string{"api"}, "<url>", "the remote cache API (or SHINSOKU_API, TURBO_API, the repository link, remoteCache.apiUrl)"}

var loginCommand = command{name: "login", summary: "Store the token of a remote cache for this user.",
	about: "The token comes from --token, SHINSOKU_TOKEN or TURBO_TOKEN, or else one line of stdin; at a terminal it is asked for\n" +
		"without echo. It is checked against the API, then kept in auth.json of the user config folder, readable only by\n" +
		"this user, and sent only to that API. shinsoku has no login service, so there is no browser or SSO login.",
	options: []option{
		apiOption,
		{[]string{"token"}, "<token>", "the token (prefer stdin or SHINSOKU_TOKEN: a flag shows in the process list)"},
		{[]string{"manual"}, "", "accepted: login always reads a token"},
		cwdOption,
	}}

var logoutCommand = command{name: "logout", summary: "Forget the stored remote cache tokens.",
	options: []option{{[]string{"api"}, "<url>", "forget only the token of this API"}}}

var linkCommand = command{name: "link", summary: "Tie this repository to a team of a remote cache.",
	about: "Writes " + linkFile + "; run then uses the remote cache (--cache=local:rw,remote:rw unless --cache says\n" +
		"otherwise) with that API and team, below the flags and variables.",
	options: []option{
		apiOption,
		{[]string{"scope"}, "<team>", "the team: team_... is sent as teamId, anything else as slug (or SHINSOKU_TEAM, TURBO_TEAM, remoteCache.teamId)"},
		{[]string{"yes"}, "", "link without asking"},
		cwdOption,
	}}

var unlinkCommand = command{name: "unlink", summary: "Remove the remote cache link of this repository.", options: []option{cwdOption}}

type credentials struct {
	Tokens map[string]string `json:"tokens"`
}

type repoLink struct {
	API  string `json:"api"`
	Team string `json:"team"`
}

func apiKey(api string) string { return strings.TrimRight(api, "/") }

func (env Env) configDir() (string, error) {
	if env.Config != "" {
		return env.Config, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("no user config folder: %w", err)
	}
	return filepath.Join(dir, "shinsoku"), nil
}

func (env Env) credentialsPath() (string, error) {
	dir, err := env.configDir()
	return filepath.Join(dir, credentialsFile), err
}

func loadCredentials(path string) (credentials, error) {
	c := credentials{Tokens: map[string]string{}}
	root, err := os.OpenRoot(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	defer root.Close()
	f, err := root.Open(filepath.Base(path))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	defer f.Close()
	if err := checkPrivate(f, path); err != nil {
		return c, err
	}
	if err := json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&c); err != nil {
		return credentials{Tokens: map[string]string{}}, fmt.Errorf("%s is not valid (fix: shinsoku logout, then login again)", path)
	}
	if c.Tokens == nil {
		c.Tokens = map[string]string{}
	}
	return c, nil
}

func saveCredentials(path string, c credentials) error {
	if len(c.Tokens) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writePrivate(path, data)
}

func writePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	name := "." + filepath.Base(path) + "-" + rand.Text() + ".tmp"
	tmp := filepath.Join(filepath.Dir(path), name)
	f, err := createPrivate(filepath.Dir(path), name)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Sync(), f.Close()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (env Env) storedToken(api string) (string, error) {
	path, err := env.credentialsPath()
	if err != nil {
		return "", err
	}
	c, err := loadCredentials(path)
	return c.Tokens[apiKey(api)], err
}

func readLink(env Env) (repoLink, error) {
	var l repoLink
	data, err := os.ReadFile(env.file(linkFile))
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return repoLink{}, fmt.Errorf("%s is not valid (fix: shinsoku unlink, then link again)", linkFile)
	}
	return l, nil
}

func checkAPI(api string) error {
	u, err := url.Parse(api)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return badUsage(fmt.Sprintf("the remote cache API %q is not an http or https URL without user info", api))
	}
	return nil
}

func validToken(tok string) bool {
	return tok != "" && len(tok) <= maxToken && !strings.ContainsFunc(tok, func(r rune) bool { return r <= ' ' || r == 0x7f })
}

func configRemote(env Env) *port.RemoteCache {
	cfg, err := loadConfig(env)
	if err != nil || cfg.Remote == nil {
		return &port.RemoteCache{}
	}
	return cfg.Remote
}

func resolveAPI(env Env, flagAPI string) (string, error) {
	link, _ := readLink(env)
	api := cmp.Or(flagAPI, env.first("SHINSOKU_API", "TURBO_API"), link.API)
	if api == "" {
		api = configRemote(env).APIURL
	}
	if api == "" {
		return "", badUsage("no remote cache API (fix: add --api <url>, or set SHINSOKU_API)")
	}
	return apiKey(api), checkAPI(api)
}

func loginCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	fset := flagSet(loginCommand)
	api := fset.String("api", "", "")
	token := fset.String("token", "", "")
	fset.Bool("manual", false, "")
	cwd := fset.String("cwd", "", "")
	sso := fset.String("sso-team", "", "")
	loginURL := fset.String("login", "", "")
	positional, err := parseArgs(loginCommand, fset, args)
	if err != nil {
		return err
	}
	switch {
	case len(positional) > 0:
		return badUsage("login takes no arguments (see shinsoku login --help)")
	case *sso != "" || *loginURL != "":
		return badUsage("shinsoku has no login service, so there is no SSO or browser login (fix: create a token with your provider and run shinsoku login, which reads it)")
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	target, err := resolveAPI(env, *api)
	if err != nil {
		return err
	}
	tok := cmp.Or(*token, env.first("SHINSOKU_TOKEN", "TURBO_TOKEN"))
	if tok == "" {
		if tok, err = readSecret(ctx, env.Stdin, stderr); err != nil {
			return err
		}
	}
	if !validToken(tok) {
		return badUsage("the token is empty, too long or holds spaces or control characters (fix: give the token alone on one line)")
	}
	link, _ := readLink(env)
	c := &remote.Client{API: target, Token: tok, Team: link.Team}
	if _, err := c.Exists(ctx, "shinsoku-login-check"); err != nil {
		return fmt.Errorf("login to %s: %w; nothing was stored", target, err)
	}
	path, err := env.credentialsPath()
	if err != nil {
		return err
	}
	creds, err := loadCredentials(path)
	if err != nil {
		fmt.Fprintf(stderr, "shinsoku: %v; it is replaced\n", err)
	}
	creds.Tokens[target] = tok
	if err := saveCredentials(path, creds); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	fmt.Fprintf(stdout, "shinsoku: logged in to %s; the token is kept in %s\n", target, path)
	return nil
}

func readSecret(ctx context.Context, in io.Reader, prompt io.Writer) (string, error) {
	if in == nil {
		return "", badUsage("no token (fix: pipe it on stdin, set SHINSOKU_TOKEN or add --token)")
	}
	if f, ok := in.(*os.File); ok {
		if restore, err := term.NoEcho(f.Fd()); err == nil {
			defer func() { _ = restore() }()
			fmt.Fprint(prompt, "token: ")
		}
	}
	type line struct {
		text string
		err  error
	}
	got := make(chan line, 1)
	go func() {
		text, err := bufio.NewReader(io.LimitReader(in, maxToken+2)).ReadString('\n')
		got <- line{text, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case l := <-got:
		if l.err != nil && !errors.Is(l.err, io.EOF) {
			return "", fmt.Errorf("reading the token: %w", l.err)
		}
		return strings.TrimSpace(l.text), nil
	}
}

func logoutCmd(env Env, args []string, stdout io.Writer) error {
	fset := flagSet(logoutCommand)
	api := fset.String("api", "", "")
	positional, err := parseArgs(logoutCommand, fset, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		return badUsage("logout takes no arguments (see shinsoku logout --help)")
	}
	path, err := env.credentialsPath()
	if err != nil {
		return err
	}
	creds, err := loadCredentials(path)
	if err != nil && *api != "" {
		return err
	}
	if *api == "" {
		if err := saveCredentials(path, credentials{}); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "shinsoku: logged out of %d remote caches\n", len(creds.Tokens))
		return nil
	}
	key := apiKey(*api)
	if _, ok := creds.Tokens[key]; !ok {
		fmt.Fprintf(stdout, "shinsoku: no token is stored for %s; stored: %s\n", key, cmp.Or(strings.Join(slices.Sorted(maps.Keys(creds.Tokens)), ", "), "none"))
		return nil
	}
	delete(creds.Tokens, key)
	if err := saveCredentials(path, creds); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "shinsoku: logged out of %s\n", key)
	return nil
}

func linkCmd(env Env, args []string, stdout, stderr io.Writer) error {
	fset := flagSet(linkCommand)
	api := fset.String("api", "", "")
	scope := fset.String("scope", "", "")
	yes := fset.Bool("yes", false, "")
	cwd := fset.String("cwd", "", "")
	positional, err := parseArgs(linkCommand, fset, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		return badUsage("link takes no arguments (see shinsoku link --help)")
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	target, err := resolveAPI(env, *api)
	if err != nil {
		return err
	}
	rc := configRemote(env)
	team := cmp.Or(*scope, env.first("SHINSOKU_TEAM", "TURBO_TEAM", "TURBO_TEAMID"), rc.TeamID, rc.TeamSlug)
	if team == "" {
		return badUsage("no team to link (fix: add --scope <team>)")
	}
	if !*yes {
		ok, err := confirm(env.Stdin, stderr, fmt.Sprintf("link %s to team %s of %s? [y/N] ", env.Dir, team, target))
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(stdout, "shinsoku: not linked")
			return nil
		}
	}
	data, err := json.MarshalIndent(repoLink{API: target, Team: team}, "", "  ")
	if err != nil {
		return err
	}
	path := env.file(linkFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "shinsoku: linked %s to team %s of %s in %s\n", env.Dir, team, target, linkFile)
	return nil
}

func confirm(in io.Reader, prompt io.Writer, question string) (bool, error) {
	f, ok := in.(*os.File)
	if !ok || !term.IsTerminal(f.Fd()) {
		return false, badUsage("link asks before it writes " + linkFile + " and stdin is not a terminal (fix: add --yes)")
	}
	fmt.Fprint(prompt, question)
	answer, err := bufio.NewReader(f).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes", nil
}

func unlinkCmd(env Env, args []string, stdout io.Writer) error {
	fset := flagSet(unlinkCommand)
	cwd := fset.String("cwd", "", "")
	positional, err := parseArgs(unlinkCommand, fset, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		return badUsage("unlink takes no arguments (see shinsoku unlink --help)")
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	err = os.Remove(env.file(linkFile))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fmt.Fprintf(stdout, "shinsoku: %s is not linked\n", env.Dir)
		return nil
	case err != nil:
		return err
	}
	fmt.Fprintf(stdout, "shinsoku: unlinked %s\n", env.Dir)
	return nil
}
