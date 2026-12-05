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
	closed, err := a.CloseArea(ctx, "close-area-ar-1", "AMR1", "ar-1", "RACK_FACE", "maintenance")
	if err != nil || closed != (subsystem.Accepted{ID: "ar-1", Status: "CLEARING"}) {
		t.Fatalf("CloseArea = %+v %v", closed, err)
	}
	reopened, err := a.ReopenArea(ctx, "reopen-area-ar-1", "AMR1", "ar-1")
	if err != nil || reopened != (subsystem.Accepted{ID: "ar-1", Status: "OPEN"}) {
		t.Fatalf("ReopenArea = %+v %v", reopened, err)
	}
	want := []memory.Call{
		{Op: "CloseArea", Key: "close-area-ar-1", SubsystemID: "AMR1", TargetID: "RACK_FACE", ClosureID: "ar-1", Reason: "maintenance"},
		{Op: "ReopenArea", Key: "reopen-area-ar-1", SubsystemID: "AMR1", ClosureID: "ar-1"},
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
