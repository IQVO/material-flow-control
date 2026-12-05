package memory_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/IQVO/material-flow-control/internal/adapters/outbound/memory"
	"github.com/IQVO/material-flow-control/internal/application/ports"
	"github.com/IQVO/material-flow-control/internal/application/subsystem"
)

// carry (Task 8 review): RecommendedInputPort is a read; it records the call but neither consumes the next queued
// Answer nor counts as a created job, so the queued refusal reaches CreateStorageJob and the first job is sj-1.
func TestARecommendedInputPortReadConsumesNoAnswerAndCreatesNoJob(t *testing.T) {
	ctx := context.Background()
	a := memory.NewAsrs()
	a.Recommended = "IN2"
	full := &subsystem.Refusal{Status: 422, Code: "storage-full", Retryable: true}
	a.Answer(full)
	if id, err := a.RecommendedInputPort(ctx, "ASRS1"); id != "IN2" || err != nil {
		t.Fatalf("RecommendedInputPort = %q %v", id, err)
	}
	req := subsystem.StorageJobRequest{Kind: "STORE", ContainerID: "TOTE-1", PortID: "IN2", Reference: "to-1.2.1"}
	if _, err := a.CreateStorageJob(ctx, "to-1.2.1", "ASRS1", req); !errors.Is(err, full) {
		t.Fatalf("the queued refusal was not returned to CreateStorageJob: %v", err)
	}
	acc, err := a.CreateStorageJob(ctx, "to-1.2.1", "ASRS1", req)
	if err != nil || acc.ID != "sj-1" {
		t.Fatalf("next job = %+v %v, want sj-1", acc, err)
	}
	calls := a.Calls()
	if len(calls) != 3 || calls[0] != (memory.Call{Op: "RecommendedInputPort", SubsystemID: "ASRS1"}) {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestTheAmrDoubleRecordsAndAnswersTheAreaClosureCalls(t *testing.T) {
	ctx := context.Background()
	a := memory.NewAmr()
	var _ ports.AmrClient = a
	closed, err := a.CloseArea(ctx, "close-area-ar-1-1", "AMR1", "ar-1-1", "RACK_FACE", "maintenance")
	if err != nil || closed != (subsystem.Accepted{ID: "ar-1-1", Status: "CLEARING"}) {
		t.Fatalf("CloseArea = %+v %v", closed, err)
	}
	reopened, err := a.ReopenArea(ctx, "reopen-area-ar-1", "AMR1", "ar-1-1")
	if err != nil || reopened != (subsystem.Accepted{ID: "ar-1-1", Status: "OPEN"}) {
		t.Fatalf("ReopenArea = %+v %v", reopened, err)
	}
	want := []memory.Call{
		{Op: "CloseArea", Key: "close-area-ar-1-1", SubsystemID: "AMR1", TargetID: "RACK_FACE", ClosureID: "ar-1-1", Reason: "maintenance"},
		{Op: "ReopenArea", Key: "reopen-area-ar-1", SubsystemID: "AMR1", ClosureID: "ar-1-1"},
	}
	if got := a.Calls(); !slices.Equal(got, want) {
		t.Fatalf("calls = %+v, want %+v", got, want)
	}
}

func TestAQueuedRefusalComesBackUnchangedFromTheAreaClosureCalls(t *testing.T) {
	ctx := context.Background()
	a := memory.NewAmr()
	busy := &subsystem.Refusal{Status: 409, Code: "area-already-closing", Retryable: true}
	gone := &subsystem.Refusal{Status: 404, Code: "closure-not-found", Retryable: true}
	a.Answer(busy, gone)
	if acc, err := a.CloseArea(ctx, "k1", "AMR1", "ar-1", "A", "r"); err != busy || acc != (subsystem.Accepted{}) {
		t.Fatalf("CloseArea = %+v %v, want the queued refusal", acc, err)
	}
	if acc, err := a.ReopenArea(ctx, "k2", "AMR1", "ar-1"); err != gone || acc != (subsystem.Accepted{}) {
		t.Fatalf("ReopenArea = %+v %v, want the queued refusal", acc, err)
	}
	if acc, err := a.CloseArea(ctx, "k1", "AMR1", "ar-1", "A", "r"); err != nil || acc.ID != "ar-1" {
		t.Fatalf("after the queue CloseArea = %+v %v", acc, err)
	}
	if n := len(a.Calls()); n != 3 {
		t.Fatalf("%d calls recorded, want 3", n)
	}
}

// The producer answers 400 invalid-parameter, for good, to a request under the id of a closure it saw reopened; the
// double does the same, and still answers a repeated id of a closure that is open with the same closure.
func TestTheAmrDoubleRefusesAClosureIDItSawReopenedAndOnlyThatOne(t *testing.T) {
	ctx := context.Background()
	a := memory.NewAmr()
	for range 2 {
		if acc, err := a.CloseArea(ctx, "k1", "AMR1", "ar-1-1", "RACK_FACE", "m"); err != nil || acc != (subsystem.Accepted{ID: "ar-1-1", Status: "CLEARING"}) {
			t.Fatalf("CloseArea = %+v %v, want the closure twice", acc, err)
		}
	}
	if _, err := a.ReopenArea(ctx, "k2", "AMR1", "ar-1-1"); err != nil {
		t.Fatal(err)
	}
	want := &subsystem.Refusal{Status: 400, Code: "invalid-parameter", Detail: "the closure id was used and reopened"}
	acc, err := a.CloseArea(ctx, "k3", "AMR1", "ar-1-1", "RACK_FACE", "m")
	var got *subsystem.Refusal
	if !errors.As(err, &got) || *got != *want || acc != (subsystem.Accepted{}) {
		t.Fatalf("CloseArea of a reopened id = %+v %v, want %+v", acc, err, want)
	}
	if acc, err := a.CloseArea(ctx, "k4", "AMR1", "ar-1-2", "RACK_FACE", "m"); err != nil || acc != (subsystem.Accepted{ID: "ar-1-2", Status: "CLEARING"}) {
		t.Fatalf("CloseArea of another id = %+v %v", acc, err)
	}
	if acc, err := a.CloseArea(ctx, "k5", "AMR1", "ar-2-1", "RACK_FACE", "m"); err != nil || acc != (subsystem.Accepted{ID: "ar-2-1", Status: "CLEARING"}) {
		t.Fatalf("CloseArea of another restriction's id = %+v %v", acc, err)
	}
}

// A reopen the producer refused did not reopen anything.
func TestAReopenTheDoubleRefusedDoesNotReopenTheClosure(t *testing.T) {
	ctx := context.Background()
	a := memory.NewAmr()
	gone := &subsystem.Refusal{Status: 404, Code: "closure-not-found", Retryable: true}
	a.Answer(nil, gone)
	if _, err := a.CloseArea(ctx, "k1", "AMR1", "ar-1-1", "A", "m"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReopenArea(ctx, "k2", "AMR1", "ar-1-1"); err != gone {
		t.Fatalf("ReopenArea = %v, want the queued refusal", err)
	}
	if acc, err := a.CloseArea(ctx, "k3", "AMR1", "ar-1-1", "A", "m"); err != nil || acc.ID != "ar-1-1" {
		t.Fatalf("CloseArea = %+v %v, want the closure: it was never reopened", acc, err)
	}
}
