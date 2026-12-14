package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestSchemaCommand(t *testing.T) {
	for _, name := range []string{"preset", "evidence", "policy", "report", "scan", "error"} {
		out := mustRun(t, nil, "schema", name)
		var doc shape
		if !uniqueJSON(out) || json.Unmarshal(out, &doc) != nil || doc["$schema"] != "https://json-schema.org/draft/2020-12/schema" || doc["additionalProperties"] != false {
			t.Errorf("invalid schema for %s", name)
		}
		if name == "preset" && !bytes.Equal(out, mustRun(t, nil, "preset", "schema")) {
			t.Error("preset schema differs by command")
		}
	}
	for _, args := range [][]string{nil, {"unknown"}, {"report", "other"}} {
		if schemaCmd(args) == nil {
			t.Errorf("accepted invalid schema arguments %v", args)
		}
	}
}

// Check actual marshaled field names, including custom JSON methods on Row
// and Result. The CLI has no runtime dependency on a JSON Schema validator.
func checkSchemaFields(t *testing.T, doc shape, value any) {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var actual shape
	if err = json.Unmarshal(b, &actual); err != nil {
		t.Fatal(err)
	}
	fields := doc["properties"].(shape)
	for k := range actual {
		if fields[k] == nil {
			t.Errorf("unrecognized field %s in %T", k, value)
		}
	}
	for _, k := range doc["required"].([]string) {
		if _, ok := actual[k]; !ok {
			t.Errorf("missing required %s in %T", k, value)
		}
	}
}

func TestSchemaOutputShapes(t *testing.T) {
	p := legacyTestPolicy(examplePreset())
	checkSchemaFields(t, schemaFor("policy"), p)
	ev := evidenceTemplate()
	checkSchemaFields(t, schemaFor("evidence"), ev)
	checkSchemaFields(t, schemaFor("error"), errorJSON(budgetError(42, 3, 30, 2)))
	checkSchemaFields(t, schemaFor("error"), errorJSON(issues{{Path: "/name", Code: "name", Message: "Invalid"}}))
	plan, err := prepare("A sentence.", p, runOptions{ev: ev})
	if err != nil {
		t.Fatal(err)
	}
	doc := reportSchema()
	props := doc["properties"].(shape)
	rep := plan.report
	checkSchemaFields(t, doc, rep)
	checkSchemaFields(t, props["plan"].(shape), rep.Plans)
	checkSchemaFields(t, props["usage"].(shape), rep.Usage)
	rows := props["units"].(shape)["items"].(shape)["oneOf"].([]shape)
	for _, stage := range []string{"then", "else"} {
		if stage == "else" {
			rep.Mode = "local"
			summarize(&rep)
		}
		items := doc[stage].(shape)["properties"].(shape)["units"].(shape)["items"].(shape)
		result := items["properties"].(shape)["results"].(shape)["items"].(shape)
		for _, row := range rep.Rows {
			i := 0
			if row.Unit == "fact" {
				i = 1
			}
			checkSchemaFields(t, rows[i], row)
			for _, res := range row.Results {
				checkSchemaFields(t, result, res)
			}
		}
	}
	for _, s := range rep.ByRule {
		checkSchemaFields(t, props["by_rule"].(shape)["additionalProperties"].(shape), s)
	}
}
