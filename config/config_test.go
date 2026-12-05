package config

import (
	"testing"
	"time"

	"conflict-manager/cmf"
)

func TestDefaults(t *testing.T) {
	c, err := Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.DB.Backend != "sdl" || c.DB.Namespace != "conflictmgr" {
		t.Fatalf("%+v", c)
	}
	f := c.FrameworkConfig()
	if f.CR.Mode != cmf.ModeIntentAware || f.DefaultControlTimespan != 500*time.Millisecond {
		t.Fatalf("%+v", f)
	}
}

// O viper entrega as chaves em minúsculas, possivelmente como map[interface{}]interface{}.
func TestLowercasedKeys(t *testing.T) {
	raw := map[string]interface{}{
		"db": map[interface{}]interface{}{"backend": "memory"},
		"cmf": map[string]interface{}{
			"mode":                     "intent_aware_origin_cmf",
			"priority":                 []interface{}{"MRO"},
			"defaultcontroltimespanms": 800,
			"parametergroups": []interface{}{map[string]interface{}{"groupname": "G",
				"parameters": []interface{}{map[string]interface{}{"changetarget": "Cell", "parametername": "HOHysteresis"}}}},
		},
	}
	c, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	f := c.FrameworkConfig()
	if c.DB.Backend != "memory" {
		t.Fatalf("%+v", c)
	}
	if f.CR.Mode != cmf.ModeIntentAware || f.CR.Priority[0] != "MRO" ||
		f.DefaultControlTimespan != 800*time.Millisecond ||
		f.ParameterGroups[0].GroupName != "G" || f.ParameterGroups[0].Parameters[0].ParameterName != "HOHysteresis" {
		t.Fatalf("%+v", f)
	}
	if _, err := cmf.New(cmf.NewMemoryDatabase(), f); err != nil {
		t.Fatal(err)
	}
}

func TestBadBackend(t *testing.T) {
	if _, err := Parse(map[string]interface{}{"db": map[string]interface{}{"backend": "x"}}); err == nil {
		t.Fatal("accepted")
	}
}

func TestOldCMFModeIsRejected(t *testing.T) {
	if _, err := Parse(map[string]interface{}{"cmf": map[string]interface{}{"mode": "priority"}}); err == nil {
		t.Fatal("legacy mode accepted")
	}
}

func TestResultsConfig(t *testing.T) {
	c, err := Parse(map[string]interface{}{
		"cmf": map[string]interface{}{"mode": "intent_aware_origin_cmf", "priority": []interface{}{"MLB", "MRO"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, on := c.ResultsConfig()
	if !on || r.Scenario != cmf.ModeIntentAware || r.Tag != "intentAware" || r.Directory != "results" || len(r.Cells) != 19 ||
		r.Sampling != "timer" || r.InitialTTT != 0.08 {
		t.Fatalf("%v %+v", on, r)
	}
	c, err = Parse(map[string]interface{}{
		"results": map[interface{}]interface{}{"enabled": false, "directory": "/out", "cells": []interface{}{1, "2"},
			"sampling": "report", "sampleintervalms": 500, "pingpongperiodms": 5000, "usersperbs": 7,
			"initial": map[string]interface{}{"cio": 1, "hyst": 0, "ttt": 0.064}},
	})
	if err != nil {
		t.Fatal(err)
	}
	r, on = c.ResultsConfig()
	if on || r.Scenario != cmf.ModeIntentAware || r.Tag != "intentAware" || r.Directory != "/out" || r.Cells[0] != "1" || r.Cells[1] != "2" ||
		r.Sampling != "report" || r.SampleInterval != 500*time.Millisecond || r.PingPongPeriod != 5*time.Second ||
		r.UsersPerBS != 7 || r.InitialCIO != 1 || r.InitialHyst != 0 || r.InitialTTT != 0.064 {
		t.Fatalf("%v %+v", on, r)
	}
}
