package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
)

// Limit is a recorded resource limit (bytes for size limits, count for processes).
// A nil *Limit means the limit was not recorded, keeping old recordings distinct
// from an explicit zero such as core size 0.
type Limit struct {
	Value     uint64
	Unlimited bool
}

// MarshalJSON encodes an unlimited limit as "unlimited" and a finite limit as a number.
func (l Limit) MarshalJSON() ([]byte, error) {
	if l.Unlimited {
		return []byte(`"unlimited"`), nil
	}
	return json.Marshal(l.Value)
}

// UnmarshalJSON decodes "unlimited" or a numeric limit in bytes or counts.
func (l *Limit) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if string(data) == `"unlimited"` {
		*l = Limit{Unlimited: true}
		return nil
	}
	var v uint64
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*l = Limit{Value: v}
	return nil
}

func (l *Limit) clone() *Limit {
	if l == nil {
		return nil
	}
	c := *l
	return &c
}

func sameLimit(a, b *Limit) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Unlimited || b.Unlimited {
		return a.Unlimited && b.Unlimited
	}
	return a.Value == b.Value
}

// Limits holds optional resource limits recorded alongside a Context.
type Limits struct {
	Stack *Limit `json:"stack,omitempty"` // bytes
	AS    *Limit `json:"as,omitempty"`    // address space in bytes
	FSize *Limit `json:"fsize,omitempty"` // file size in bytes
	NProc *Limit `json:"nproc,omitempty"` // process count
	Core  *Limit `json:"core,omitempty"`  // core size in bytes
}

func (l Limits) clone() Limits {
	return Limits{
		Stack: l.Stack.clone(),
		AS:    l.AS.clone(),
		FSize: l.FSize.clone(),
		NProc: l.NProc.clone(),
		Core:  l.Core.clone(),
	}
}

func (l Limits) any() bool {
	return l.Stack != nil || l.AS != nil || l.FSize != nil || l.NProc != nil || l.Core != nil
}

type resourceSpec struct {
	kind     string
	name     string
	setupKey string
	flag     string
	isSize   bool
	get      func(Limits) *Limit
	set      func(*Limits, *Limit)
}

var resourceSpecs = []resourceSpec{
	{
		kind: "stack", name: "stack size", setupKey: "stack size", flag: "-s", isSize: true,
		get: func(l Limits) *Limit { return l.Stack },
		set: func(l *Limits, v *Limit) { l.Stack = v },
	},
	{
		kind: "as", name: "address-space limit", setupKey: "address space", flag: "-v", isSize: true,
		get: func(l Limits) *Limit { return l.AS },
		set: func(l *Limits, v *Limit) { l.AS = v },
	},
	{
		kind: "fsize", name: "file-size limit", setupKey: "file size", flag: "-f", isSize: true,
		get: func(l Limits) *Limit { return l.FSize },
		set: func(l *Limits, v *Limit) { l.FSize = v },
	},
	{
		kind: "nproc", name: "process limit", setupKey: "processes", flag: "-u", isSize: false,
		get: func(l Limits) *Limit { return l.NProc },
		set: func(l *Limits, v *Limit) { l.NProc = v },
	},
	{
		kind: "core", name: "core-file limit", setupKey: "core size", flag: "-c", isSize: true,
		get: func(l Limits) *Limit { return l.Core },
		set: func(l *Limits, v *Limit) { l.Core = v },
	},
}

func specByKind(kind string) (resourceSpec, bool) {
	for _, s := range resourceSpecs {
		if s.kind == kind {
			return s, true
		}
	}
	return resourceSpec{}, false
}

func formatLimit(spec resourceSpec, l *Limit) string {
	if l == nil {
		return "unknown"
	}
	if l.Unlimited {
		return "unlimited"
	}
	if !spec.isSize || l.Value == 0 {
		return strconv.FormatUint(l.Value, 10)
	}
	if l.Value%(1024*1024) == 0 {
		return fmt.Sprintf("%d MiB", l.Value/(1024*1024))
	}
	if l.Value%1024 == 0 {
		return fmt.Sprintf("%d KiB", l.Value/1024)
	}
	return fmt.Sprintf("%d bytes", l.Value)
}

func ulimitFix(spec resourceSpec, l *Limit) string {
	if l == nil {
		return ""
	}
	if l.Unlimited {
		return fmt.Sprintf("ulimit %s unlimited   (before the command)", spec.flag)
	}
	if !spec.isSize || l.Value == 0 {
		return fmt.Sprintf("ulimit %s %d   (before the command)", spec.flag, l.Value)
	}
	kib := (l.Value + 1023) / 1024
	if kib == 0 {
		kib = 1
	}
	return fmt.Sprintf("ulimit %s %d   (before the command)", spec.flag, kib)
}
