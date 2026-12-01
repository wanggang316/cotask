package cli

import (
	"reflect"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

func TestRuntimesOfOneMachineMakeOneMachine(t *testing.T) {
	got := groupMachines([]models.Runtime{
		{DaemonID: "a", Name: "Mac", Provider: "cursor", Status: "online"},
		{DaemonID: "b", Name: "Box", Provider: "claude", Status: "offline"},
		{DaemonID: "a", Name: "Mac", Provider: "codex", Status: "offline"},
		{DaemonID: "a", Name: "Mac", Provider: "claude", Status: "offline"},
	})
	want := []machine{
		{DaemonID: "a", Name: "Mac", Online: true, Providers: []string{"claude", "codex", "cursor"}},
		{DaemonID: "b", Name: "Box", Online: false, Providers: []string{"claude"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
