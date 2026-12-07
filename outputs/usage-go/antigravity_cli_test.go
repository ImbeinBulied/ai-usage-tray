package main

import (
	"testing"
	"time"
)

func TestParseAntigravityCLIUsage(t *testing.T) {
	result, err := parseAntigravityUsage([]byte(`{
		"status":"SUCCESS",
		"command":{"name":"usage","data":{"groups":[
			{"name":"Gemini Models","buckets":[
				{"id":"gemini-5h","window":"5h","remaining_fraction":1,"reset_time":"1970-01-01T00:00:00Z"},
				{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.5,"reset_time":"2026-12-09T07:01:05Z"}
			]},
			{"name":"Claude and GPT models","buckets":[
				{"id":"3p-5h","window":"5h","remaining_fraction":0},
				{"id":"3p-weekly","window":"weekly","remaining_fraction":0.75}
			]}
		]}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	short := result["Antigravity/Gemini/5h"]
	weekly := result["Antigravity/Gemini/Weekly"]
	if len(result) != 4 || short.Left != 100 || short.Length != 5*time.Hour || !short.Reset.IsZero() ||
		weekly.Left != 50 || weekly.Length != week || weekly.Reset.IsZero() ||
		result["Antigravity/Claude & GPT/Weekly"].Left != 75 || result["Antigravity/Claude & GPT/5h"].Left != 0 {
		t.Fatalf("unexpected CLI quota windows: %+v", result)
	}
}
