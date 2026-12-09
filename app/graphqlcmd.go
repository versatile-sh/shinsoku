package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
)

type graphQLRequest struct {
	positional []string
	schema     bool
	variables  string
	cwd        string
	gate       string
	set        map[string]bool
}

var graphQLFlags = []string{"schema", "variables", "gate", "cwd", "json"}

func graphQLArg(arg string) bool {
	if slices.Contains([]string{"packages", "ls", "tasks", "affected"}, arg) {
		return false
	}
	text := strings.TrimSpace(arg)
	if strings.HasSuffix(arg, ".gql") || strings.HasSuffix(arg, ".graphql") || strings.HasPrefix(text, "{") {
		return true
	}
	return slices.ContainsFunc([]string{"query", "mutation", "subscription"}, func(op string) bool { return strings.HasPrefix(text, op) })
}

func graphQLCmd(ctx context.Context, env Env, r graphQLRequest, stdout, stderr io.Writer) error {
	for _, name := range slices.Sorted(maps.Keys(r.set)) {
		if !slices.Contains(graphQLFlags, name) {
			return badUsage(fmt.Sprintf("--%s belongs to query packages, tasks and affected; a GraphQL query takes --variables, --gate and --cwd (fix: drop --%s, or ask it in the query)", name, name))
		}
	}
	switch {
	case r.schema && len(r.positional) > 0:
		return badUsage("query --schema prints the schema and takes no query (fix: drop the query, or drop --schema)")
	case r.schema && r.variables != "":
		return badUsage("query --variables needs a query, and --schema takes none")
	case r.schema:
		_, err := io.WriteString(stdout, gqlSDL())
		return err
	case len(r.positional) == 0:
		return badUsage("query --variables needs a GraphQL query (see shinsoku query --help)")
	case len(r.positional) > 1:
		return badUsage(fmt.Sprintf("query takes one GraphQL query, got %d arguments (fix: quote the query as one argument)", len(r.positional)))
	}
	src, err := graphQLSource(env, r.positional[0])
	if err != nil {
		return err
	}
	vars, err := graphQLVariables(env, r.variables)
	if err != nil {
		return err
	}
	if env, err = env.at(r.cwd); err != nil {
		return err
	}
	x := &gqlExec{env: env, gate: r.gate, stderr: stderr}
	resp := runGraphQL(ctx, x, src, vars)
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(resp); err != nil {
		return err
	}
	if len(resp.Errors) > 0 {
		return errors.New("query: " + resp.Errors[0].Message)
	}
	return nil
}

func graphQLSource(env Env, arg string) (string, error) {
	if !strings.HasSuffix(arg, ".gql") && !strings.HasSuffix(arg, ".graphql") {
		return arg, nil
	}
	data, err := os.ReadFile(env.file(arg))
	if err != nil {
		return "", badUsage(fmt.Sprintf("query %s: %v", arg, err))
	}
	return string(data), nil
}

func graphQLVariables(env Env, arg string) (map[string]any, error) {
	if arg == "" {
		return map[string]any{}, nil
	}
	data := []byte(arg)
	if !strings.HasPrefix(strings.TrimSpace(arg), "{") {
		var err error
		if data, err = os.ReadFile(env.file(arg)); err != nil {
			return nil, badUsage(fmt.Sprintf("--variables %s: %v", arg, err))
		}
	}
	var vars map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&vars); err != nil || vars == nil {
		return nil, badUsage(fmt.Sprintf("--variables %s is not a JSON object such as {\"base\": \"main\"}", arg))
	}
	return vars, nil
}
