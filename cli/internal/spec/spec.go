// Package spec reads spec.json written by the clarify skill, see skill/spec.schema.json. Lenient: a broken item is
// dropped, so one mistake of the agent does not hide the rest of the spec.
package spec

import (
	"errors"
	"slices"

	"github.com/elevenetc/clarity/cli/internal/doc"
)

var (
	actorKinds       = []string{"human", "service", "external", "scheduler"}
	stepSizes        = []string{"easy", "mid", "hard"}
	questionStatuses = []string{"open", "assumed", "answered", "obsolete"}
)

type Spec struct {
	Title     string     `json:"title"`
	Sources   []string   `json:"sources"`
	Clarified any        `json:"clarified"`
	Goal      string     `json:"goal"`
	Actors    []Actor    `json:"actors"`
	Entities  []Entity   `json:"entities"`
	Flows     []Flow     `json:"flows"`
	Steps     []Step     `json:"steps"`
	Questions []Question `json:"questions"`
	Changes   []Change   `json:"changes"`
}

type Actor struct {
	Name string `json:"name"`
	Kind any    `json:"kind"`
	Role string `json:"role"`
}

type Entity struct {
	Name       string `json:"name"`
	Properties string `json:"properties"`
	Notes      string `json:"notes"`
}

type Flow struct {
	ID    any    `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

type Step struct {
	ID       any    `json:"id"`
	Text     string `json:"text"`
	DoneWhen any    `json:"doneWhen"`
	Size     any    `json:"size"`
}

type Question struct {
	ID          string   `json:"id"`
	Blocking    bool     `json:"blocking"`
	Priority    any      `json:"priority"`
	Text        string   `json:"text"`
	Options     []Option `json:"options"`
	Status      string   `json:"status"`
	Answer      any      `json:"answer"`
	Source      any      `json:"source"`
	DerivedFrom any      `json:"derivedFrom"`
}

type Option struct {
	Text    string `json:"text"`
	Default bool   `json:"default"`
	Why     any    `json:"why"`
}

type Change struct {
	Date    any    `json:"date"`
	Summary string `json:"summary"`
}

func textOr(value any, fallback string) string {
	if text, ok := value.(string); ok && doc.IsText(text) {
		return text
	}
	return fallback
}

func enumOrNil(value any, allowed []string) any {
	if text, ok := value.(string); ok && slices.Contains(allowed, text) {
		return text
	}
	return nil
}

func withText(values []any, key string) []doc.Doc {
	objects := []doc.Doc{}
	for _, object := range doc.Objects(values) {
		if doc.IsText(object[key]) {
			objects = append(objects, object)
		}
	}
	return objects
}

func parseQuestion(question doc.Doc) Question {
	options := []Option{}
	for _, option := range withText(doc.List(question, "options"), "text") {
		options = append(options, Option{
			Text:    option["text"].(string),
			Default: option["default"] == true,
			Why:     doc.TextOr(option["why"], nil),
		})
	}
	blocking := question["blocking"] != false
	var priority any
	if number, ok := question["priority"].(float64); ok && number > 0 && number == float64(int64(number)) {
		priority = number
	}
	status := enumOrNil(question["status"], questionStatuses)
	if status == nil {
		status = "assumed"
		if blocking {
			status = "open"
		}
	}
	return Question{
		ID:          question["id"].(string),
		Blocking:    blocking,
		Priority:    priority,
		Text:        question["text"].(string),
		Options:     options,
		Status:      status.(string),
		Answer:      doc.TextOr(question["answer"], nil),
		Source:      doc.TextOr(question["source"], nil),
		DerivedFrom: doc.TextOr(question["derivedFrom"], nil),
	}
}

func Parse(data []byte) (*Spec, error) {
	value, err := doc.Parse(data)
	if err != nil {
		return nil, err
	}
	content, ok := doc.Object(value)
	if !ok {
		return nil, errors.New("Spec is not a JSON object")
	}
	result := &Spec{
		Title:     textOr(content["title"], ""),
		Sources:   []string{},
		Clarified: doc.TextOr(content["clarified"], nil),
		Goal:      textOr(content["goal"], ""),
		Actors:    []Actor{},
		Entities:  []Entity{},
		Flows:     []Flow{},
		Steps:     []Step{},
		Questions: []Question{},
		Changes:   []Change{},
	}
	for _, source := range doc.List(content, "sources") {
		if doc.IsText(source) {
			result.Sources = append(result.Sources, source.(string))
		}
	}
	for _, actor := range withText(doc.List(content, "actors"), "name") {
		result.Actors = append(result.Actors, Actor{
			Name: actor["name"].(string), Kind: enumOrNil(actor["kind"], actorKinds), Role: textOr(actor["role"], ""),
		})
	}
	for _, entity := range withText(doc.List(content, "entities"), "name") {
		result.Entities = append(result.Entities, Entity{
			Name: entity["name"].(string), Properties: textOr(entity["properties"], ""), Notes: textOr(entity["notes"], ""),
		})
	}
	for _, flow := range withText(doc.List(content, "flows"), "body") {
		result.Flows = append(result.Flows, Flow{
			ID: doc.TextOr(flow["id"], nil), Title: textOr(flow["title"], ""), Body: flow["body"].(string),
		})
	}
	for _, step := range withText(doc.List(content, "steps"), "text") {
		result.Steps = append(result.Steps, Step{
			ID:       doc.TextOr(step["id"], nil),
			Text:     step["text"].(string),
			DoneWhen: doc.TextOr(step["doneWhen"], nil),
			Size:     enumOrNil(step["size"], stepSizes),
		})
	}
	for _, question := range withText(doc.List(content, "questions"), "text") {
		if doc.IsText(question["id"]) {
			result.Questions = append(result.Questions, parseQuestion(question))
		}
	}
	for _, change := range withText(doc.List(content, "changes"), "summary") {
		result.Changes = append(result.Changes, Change{Date: doc.TextOr(change["date"], nil), Summary: change["summary"].(string)})
	}
	return result, nil
}

func FindQuestion(spec *Spec, id string) *Question {
	if spec == nil {
		return nil
	}
	for i := range spec.Questions {
		if spec.Questions[i].ID == id {
			return &spec.Questions[i]
		}
	}
	return nil
}
