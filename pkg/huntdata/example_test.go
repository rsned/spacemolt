package huntdata

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func targetScored(t *testing.T) Scored {
	t.Helper()
	s := endedSortie("s", "pirate-5", day(9, 0))
	s.Decisions[1].OptionID = "crt_b"
	s.Decisions[1].Source = "explore"
	s.Decisions[1].Epsilon = 0.15
	return scoreOf(t, s, 2)
}

func TestBuildExampleNumbersOptions(t *testing.T) {
	ex, ok := BuildExample(targetScored(t), SplitTrain)
	if !ok {
		t.Fatal("want an example")
	}
	if len(ex.Messages) != 3 || ex.Messages[0].Role != "system" || ex.Messages[0].Content != SystemPrompt ||
		ex.Messages[1].Role != "user" || ex.Messages[2].Role != "assistant" {
		t.Fatalf("messages = %+v", ex.Messages)
	}
	m := ex.Meta
	if len(m.OptionIDs) != 3 || m.Chosen < 1 || m.Rule < 1 || m.OptionIDs[m.Chosen-1] != "crt_b" || m.OptionIDs[m.Rule-1] != "crt_a" {
		t.Fatalf("meta = %+v", m)
	}
	if ex.Messages[2].Content != strconv.Itoa(m.Chosen) {
		t.Errorf("assistant = %q, chosen = %d", ex.Messages[2].Content, m.Chosen)
	}
	user := ex.Messages[1].Content
	// crt_b is the one option at full hull: its number must carry hull 60.
	want := fmt.Sprintf(`{"n":%d,"admissible":true,"danger":0.0139,"hull":60,`, m.Chosen)
	if !strings.HasPrefix(user, `{"kind":"target","state":{`) || !strings.Contains(user, want) || strings.Contains(user, "crt_b") {
		t.Errorf("user = %s\nwant it to contain %s", user, want)
	}
}

// The worker lists the quarry first and the rule's pick is usually option 1:
// in record order the answer was "1" in 7,208 of 7,753 real target examples.
func TestBuildExampleShufflesOptionOrder(t *testing.T) {
	seen := map[int]int{}
	for seq := range 300 {
		sc := targetScored(t)
		sc.Seq = seq
		sc.Decision.OptionID, sc.OptionID = "crt_a", "crt_a"
		ex, _ := BuildExample(sc, SplitTrain)
		seen[ex.Meta.Chosen]++
		again, _ := BuildExample(sc, SplitTrain)
		if again.Messages[1].Content != ex.Messages[1].Content {
			t.Fatal("order differs between builds of the same decision")
		}
	}
	for n := 1; n <= 3; n++ {
		if seen[n] < 60 {
			t.Errorf("the chosen option was number %d in %d of 300 examples; want about 100", n, seen[n])
		}
	}
}

func TestBuildExampleDropsIdentityFields(t *testing.T) {
	ex, _ := BuildExample(targetScored(t), SplitTrain)
	for _, bad := range []string{"agent_id", "worker_commit", "module_id", "game_version", "no_explore", `"tick"`} {
		if strings.Contains(ex.Messages[1].Content, bad) {
			t.Errorf("user content carries %s", bad)
		}
	}
	if !strings.Contains(ex.Messages[1].Content, `"ship_class":"gauntlet"`) {
		t.Errorf("state lost: %s", ex.Messages[1].Content)
	}
}

func TestBuildExampleIsDeterministic(t *testing.T) {
	sc := targetScored(t)
	first, _ := BuildExample(sc, SplitTrain)
	for range 20 {
		if ex, _ := BuildExample(sc, SplitTrain); ex.Messages[1].Content != first.Messages[1].Content {
			t.Fatal("user content differs between builds")
		}
	}
}

func TestBuildExampleSkipsUnscored(t *testing.T) {
	sc := targetScored(t)
	for _, st := range []string{StatusUnscored, StatusInvalid} {
		sc.Status = st
		if _, ok := BuildExample(sc, SplitTrain); ok {
			t.Errorf("status %s gave an example", st)
		}
	}
}

func TestBuildExampleCarriesScoreAndSplit(t *testing.T) {
	sc := targetScored(t)
	ex, _ := BuildExample(sc, SplitValidation)
	m := ex.Meta
	if m.Split != SplitValidation || m.Score != sc.Score || m.Parts["killed"] != 1 || !near(m.Propensity, 0.075) ||
		m.Source != "explore" || m.SortieID != "s" || m.AgentID != "pirate-5" || m.Seq != 2 || m.Kind != "target" {
		t.Errorf("meta = %+v", m)
	}
}
