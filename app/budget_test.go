package app

import (
	"testing"

	"github.com/versatile-sh/shinsoku/schema"
)

func TestBudgetEstimatesComeFromTheRunsOfTheSameGate(t *testing.T) {
	env := Env{Dir: t.TempDir()}
	store := env.store()
	for gate, rss := range map[string]int64{"check": 2048, "other": 9999} {
		dir, err := store.Create(gate)
		if err != nil {
			t.Fatal(err)
		}
		step := schema.StepRun{ID: "test", Status: schema.StatusPassed, WallMS: 1000, UserCPUMS: 3000, PeakRSSKiB: rss}
		if err := store.Save(dir, schema.Report{Gate: gate, Steps: []schema.StepRun{step}}); err != nil {
			t.Fatal(err)
		}
	}
	b := resourceBudget(env, "check", runSpec{cpus: 8, memKiB: 4096})
	got, ok := b.Estimate("test")
	if !ok || got.CPUs != 3 || got.MemKiB != 2048 {
		t.Fatalf("got %+v ok=%t", got, ok)
	}
	if _, ok := b.Estimate("lint"); ok {
		t.Fatal("estimate for a step with no record")
	}
}

func TestBudgetIsOffWithoutLimitsAndInSerial(t *testing.T) {
	env := Env{Dir: t.TempDir()}
	if b := resourceBudget(env, "check", runSpec{}); b.Estimate != nil {
		t.Error("budget on with no limit")
	}
	if b := resourceBudget(env, "check", runSpec{cpus: 8, serial: true}); b.Estimate != nil {
		t.Error("budget on in serial")
	}
}
