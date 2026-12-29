package spec

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const complete = `{
  "title": "Echo service",
  "sources": ["PROJ-123"],
  "clarified": "2026-01-02",
  "goal": "An HTTP endpoint returns the posted text.",
  "actors": [{"name": "Client", "kind": "human", "role": "Posts text"}],
  "entities": [{"name": "Message", "properties": "text: string, max 1000 chars", "notes": "new"}],
  "flows": [{"id": "F1", "title": "Echo", "body": "1. Client → POST /echo → same text"}],
  "steps": [{"id": "S1", "text": "Add endpoint", "doneWhen": "a test passes", "size": "easy"}],
  "questions": [
    {"id": "Q1", "blocking": true, "priority": 1, "text": "Which stack?",
     "options": [{"text": "Go", "default": true, "why": "small"}, {"text": "Kotlin"}], "status": "open", "answer": null, "source": null},
    {"id": "Q2", "blocking": false, "text": "Port?", "options": [], "status": "assumed", "answer": "8080", "source": "default"},
    {"id": "Q3", "blocking": true, "text": "Auth?", "options": [], "status": "obsolete", "answer": null, "source": null, "derivedFrom": "Q1"}
  ],
  "changes": [{"date": "2026-01-03", "summary": "Added auth"}]
}`

func parse(t *testing.T, text string) *Spec {
	t.Helper()
	parsed, err := Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func assertJSON(t *testing.T, actual any, expected string) {
	t.Helper()
	data, _ := json.Marshal(actual)
	var a, e any
	_ = json.Unmarshal(data, &a)
	if err := json.Unmarshal([]byte(expected), &e); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, e) {
		t.Fatalf("got %s, want %s", data, expected)
	}
}

func TestParsesACompleteSpec(t *testing.T) {
	spec := parse(t, complete)
	assertJSON(t, spec.Title, `"Echo service"`)
	assertJSON(t, spec.Sources, `["PROJ-123"]`)
	assertJSON(t, spec.Actors, `[{"name": "Client", "kind": "human", "role": "Posts text"}]`)
	assertJSON(t, spec.Steps, `[{"id": "S1", "text": "Add endpoint", "doneWhen": "a test passes", "size": "easy"}]`)
	assertJSON(t, spec.Questions[0], `{
		"id": "Q1", "blocking": true, "priority": 1, "text": "Which stack?",
		"options": [{"text": "Go", "default": true, "why": "small"}, {"text": "Kotlin", "default": false, "why": null}],
		"status": "open", "answer": null, "source": null, "derivedFrom": null
	}`)
	assertJSON(t, spec.Questions[2].DerivedFrom, `"Q1"`)
	assertJSON(t, spec.Changes, `[{"date": "2026-01-03", "summary": "Added auth"}]`)
}

func TestDropsBrokenItemsAndKeepsTheRest(t *testing.T) {
	spec := parse(t, `{
		"actors": [{"name": "Client", "kind": "robot"}, {"kind": "human"}, "Client"],
		"steps": [{"text": "Add endpoint", "size": "huge"}, {"size": "easy"}],
		"questions": [{"id": "Q1", "text": "Stack?", "options": [{"text": ""}, "Go", {"text": "Kotlin"}]}, {"text": "No id"}],
		"changes": "none"
	}`)
	assertJSON(t, spec.Title, `""`)
	assertJSON(t, spec.Goal, `""`)
	assertJSON(t, spec.Actors, `[{"name": "Client", "kind": null, "role": ""}]`)
	assertJSON(t, spec.Steps, `[{"id": null, "text": "Add endpoint", "doneWhen": null, "size": null}]`)
	if len(spec.Questions) != 1 {
		t.Fatalf("questions: %d", len(spec.Questions))
	}
	assertJSON(t, spec.Questions[0].Options, `[{"text": "Kotlin", "default": false, "why": null}]`)
	assertJSON(t, spec.Changes, `[]`)
}

func TestQuestionWithoutAKnownStatusIsOpenWhenBlockingAndAssumedOtherwise(t *testing.T) {
	spec := parse(t, `{"questions": [{"id": "Q1", "text": "Stack?", "status": "maybe"}, {"id": "Q2", "text": "Port?", "blocking": false}]}`)
	got := [][2]any{{spec.Questions[0].Blocking, spec.Questions[0].Status}, {spec.Questions[1].Blocking, spec.Questions[1].Status}}
	want := [][2]any{{true, "open"}, {false, "assumed"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestRejectsWhatIsNotAJSONObject(t *testing.T) {
	if _, err := Parse([]byte(`{"title": `)); err == nil {
		t.Fatal("broken JSON accepted")
	}
	for _, text := range []string{"[]", "null"} {
		if _, err := Parse([]byte(text)); err == nil || !strings.Contains(err.Error(), "not a JSON object") {
			t.Fatalf("%s: %v", text, err)
		}
	}
}

func TestFindsAQuestionByItsID(t *testing.T) {
	spec := parse(t, complete)
	if FindQuestion(spec, "Q2").Answer != "8080" {
		t.Fatal("Q2 not found")
	}
	if FindQuestion(spec, "Q9") != nil || FindQuestion(nil, "Q1") != nil {
		t.Fatal("unknown question found")
	}
}
