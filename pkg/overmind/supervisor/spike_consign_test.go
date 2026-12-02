package supervisor

import (
	"context"
	"testing"
)

func TestSupervisorForwardsSpikeConsign(t *testing.T) {
	spawn := DefaultSpawn("true", "", "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd, err := spawn(ctx, WorkerSpec{AgentID: "mb-1", Role: "marketbot",
		SpikeConsign: true, SpikeKeep: []string{"ghost_rounds:500"}}, "/tmp/does-not-matter.sock")
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	_ = cmd.Wait()
	if !hasArg(cmd.Args, "--spike-consign") {
		t.Errorf("args %v missing --spike-consign", cmd.Args)
	}
	if !hasArgPair(cmd.Args, "--spike-keep", "ghost_rounds:500") {
		t.Errorf("args %v missing --spike-keep ghost_rounds:500", cmd.Args)
	}
	cmd, err = spawn(ctx, WorkerSpec{AgentID: "plain"}, "/tmp/does-not-matter.sock")
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	_ = cmd.Wait()
	if hasArg(cmd.Args, "--spike-consign") || hasArg(cmd.Args, "--spike-keep") {
		t.Errorf("args %v must not carry spike flags", cmd.Args)
	}
}
