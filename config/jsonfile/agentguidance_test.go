package jsonfile_test

import (
	"testing"

	"github.com/versatile-sh/shinsoku/config/jsonfile"
)

func TestAgentGuidanceIsReadAndWrittenBack(t *testing.T) {
	cfg, err := jsonfile.Parse("turbo.json", []byte(`{"agentGuidance": true, "tasks": {"b": {}}}`))
	if err != nil || !cfg.AgentGuidance || len(cfg.Notices) != 0 {
		t.Fatalf("%v %+v", err, cfg)
	}
	out, err := jsonfile.Encode(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := jsonfile.Parse("shinsoku.json", out); err != nil || !again.AgentGuidance {
		t.Fatalf("round trip %v\n%s", err, out)
	}
	if off, err := jsonfile.Parse("turbo.json", []byte(`{"tasks": {"b": {}}}`)); err != nil || off.AgentGuidance {
		t.Fatalf("the default: %v %+v", err, off)
	}
}
