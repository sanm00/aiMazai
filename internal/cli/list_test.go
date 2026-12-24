package cli

import (
	"context"
	"testing"

	"mazai/internal/bridge"
	"mazai/internal/settings"
)

func TestChannelsUseLocalMetadataOnly(t *testing.T) {
	original := adapters
	defer func() { adapters = original }()
	adapters = append(adapters, adapter{
		name: "other", capabilities: []string{"send"},
		bound: func(settings.Config) (bool, error) { return true, nil },
		open:  func(context.Context) (account, error) { panic("unexpected discovery") },
	})

	rows := channels(settings.Config{Default: "other"}, bridge.Result{Channel: "other", Listening: true})
	if len(rows) != 2 || rows[0].Default || rows[0].Status != "unbound" || !rows[1].Default || rows[1].Status != "listening" || len(rows[1].Capabilities) != 1 {
		t.Fatal(rows)
	}
	if rows := channels(settings.Config{}, bridge.Result{Channel: "demo", Listening: true}); rows[1].Status != "idle" {
		t.Fatal(rows)
	}
}
