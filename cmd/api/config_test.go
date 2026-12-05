package main

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func full() map[string]string {
	return map[string]string{"DATABASE_URL": "postgres://u@db:5432/mfc", "KAFKA_BROKERS": "k1:9092,k2:9092",
		"ASRS_CONTROL_URL": "http://asrs-control", "AMR_FLEET_CONTROL_URL": "http://amr-fleet-control", "MFC_LAYOUT_FILE": "/etc/mfc/layout.yaml"}
}

func TestAMissingMandatoryVariableIsABootErrorNamingIt(t *testing.T) {
	for _, name := range []string{"DATABASE_URL", "KAFKA_BROKERS", "ASRS_CONTROL_URL", "AMR_FLEET_CONTROL_URL", "MFC_LAYOUT_FILE"} {
		m := full()
		delete(m, name)
		if _, err := loadConfig(env(m)); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("without %s: %v", name, err)
		}
	}
}

func TestTheDefaultsAreTheDocumentedOnes(t *testing.T) {
	c, err := loadConfig(env(full()))
	if err != nil {
		t.Fatal(err)
	}
	if processDefaultsDiffer(c) || tunableDefaultsDiffer(c) {
		t.Fatalf("config = %+v", c)
	}
}

// The brief's single condition split in two helpers for cyclop (max 15); every comparison is
// byte-identical to the brief's TestTheDefaultsAreTheDocumentedOnes and in the same order.
func processDefaultsDiffer(c config) bool {
	return c.Addr != ":8080" || c.LogLevel != "info" || c.MigrationsURL != "postgres://u@db:5432/mfc" || len(c.Brokers) != 2 ||
		c.AsrsGroup != "material-flow-control.asrs-control-events" || c.AmrGroup != "material-flow-control.amr-fleet-control-events" ||
		c.OutboxInterval != 250*time.Millisecond || c.OutboxBatch != 100 || c.OutboxMaxAttempts != 20
}

func tunableDefaultsDiffer(c config) bool {
	return c.UseCases.LegRetryLimit != 2 || c.UseCases.LegRequestDeadline != 300*time.Second || c.UseCases.LegTimeout != 900*time.Second ||
		c.UseCases.AreaCommandRetry != 5*time.Second || c.UseCases.AreaCloseDeadline != 60*time.Second ||
		c.SubsystemTimeout != 5*time.Second || c.DispatchPoll != 200*time.Millisecond || c.TickInterval != time.Second ||
		c.ServiceName != "material-flow-control" || c.OTLPEndpoint != ""
}

func TestTheAreaTunablesAreReadInSeconds(t *testing.T) {
	m := full()
	m["AREA_COMMAND_RETRY_SECONDS"], m["AREA_CLOSE_DEADLINE_SECONDS"] = "7", "90"
	c, err := loadConfig(env(m))
	if err != nil || c.UseCases.AreaCommandRetry != 7*time.Second || c.UseCases.AreaCloseDeadline != 90*time.Second {
		t.Fatalf("config = %+v %v", c.UseCases, err)
	}
	for _, name := range []string{"AREA_COMMAND_RETRY_SECONDS", "AREA_CLOSE_DEADLINE_SECONDS"} {
		m = full()
		m[name] = "soon"
		if _, err := loadConfig(env(m)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=soon: err = %v", name, err)
		}
	}
}

func TestANonNumericTunableIsABootError(t *testing.T) {
	m := full()
	m["LEG_TIMEOUT_SECONDS"] = "soon"
	if _, err := loadConfig(env(m)); err == nil || !strings.Contains(err.Error(), "LEG_TIMEOUT_SECONDS") {
		t.Fatalf("err = %v", err)
	}
	m = full()
	m["LEG_RETRY_LIMIT"] = "-1"
	if _, err := loadConfig(env(m)); err == nil || !strings.Contains(err.Error(), "LEG_RETRY_LIMIT") {
		t.Fatalf("negative = %v", err)
	}
}

// carry (Task 19 review): an interval, timeout or deadline of 0 is a boot error naming it (time.NewTicker
// panics on 0; an http.Client Timeout of 0 means no timeout; a 0 leg timeout fails every leg).
func TestAZeroIntervalOrTimeoutIsABootError(t *testing.T) {
	for _, name := range []string{"OUTBOX_INTERVAL_MS", "SUBSYSTEM_TIMEOUT_MS", "DISPATCH_POLL_MS", "TICK_INTERVAL_MS",
		"LEG_REQUEST_DEADLINE_SECONDS", "LEG_TIMEOUT_SECONDS", "AREA_COMMAND_RETRY_SECONDS", "AREA_CLOSE_DEADLINE_SECONDS", "OUTBOX_BATCH"} {
		m := full()
		m[name] = "0"
		if _, err := loadConfig(env(m)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=0: err = %v, want a boot error naming it", name, err)
		}
	}
}

// ruling P4-R14: OUTBOX_MAX_ATTEMPTS=0 would disable the relay's attempt cap, so it is a boot error; a
// LEG_RETRY_LIMIT of 0 (never retry a failed leg) stays legitimate.
func TestAZeroAttemptCapIsABootErrorAndAZeroRetryLimitIsNot(t *testing.T) {
	m := full()
	m["OUTBOX_MAX_ATTEMPTS"] = "0"
	if _, err := loadConfig(env(m)); err == nil || !strings.Contains(err.Error(), "OUTBOX_MAX_ATTEMPTS must be a positive integer") {
		t.Fatalf("OUTBOX_MAX_ATTEMPTS=0: err = %v, want a boot error naming it", err)
	}
	m = full()
	m["LEG_RETRY_LIMIT"] = "0"
	if c, err := loadConfig(env(m)); err != nil || c.UseCases.LegRetryLimit != 0 {
		t.Fatalf("LEG_RETRY_LIMIT=0: %+v, %v, want accepted as 0", c.UseCases, err)
	}
}

// carry (Task 19 review): one boot error names EVERY missing mandatory variable at once.
func TestAnEmptyEnvironmentNamesEveryMandatoryVariableAtOnce(t *testing.T) {
	_, err := loadConfig(env(map[string]string{}))
	for _, name := range []string{"DATABASE_URL", "KAFKA_BROKERS", "ASRS_CONTROL_URL", "AMR_FLEET_CONTROL_URL", "MFC_LAYOUT_FILE"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("err = %v, want it to name %s", err, name)
		}
	}
}

// A close that never got its answer is judged at AREA_CLOSE_DEADLINE_SECONDS: by then every call that was sent has
// ended, which holds only while a call (SUBSYSTEM_TIMEOUT_MS) is shorter than the deadline.
func TestTheCloseDeadlineMustBeLongerThanTheSubsystemTimeout(t *testing.T) {
	for _, c := range []struct {
		timeoutMS, deadlineS string
		ok                   bool
	}{
		{"59999", "60", true},
		{"60000", "60", false},
		{"60001", "60", false},
		{"60000", "61", true},
		{"120000", "60", false},
		{"5000", "60", true},
	} {
		m := full()
		m["SUBSYSTEM_TIMEOUT_MS"], m["AREA_CLOSE_DEADLINE_SECONDS"] = c.timeoutMS, c.deadlineS
		_, err := loadConfig(env(m))
		if c.ok != (err == nil) {
			t.Errorf("timeout %s ms, deadline %s s: err = %v, want ok %v", c.timeoutMS, c.deadlineS, err, c.ok)
		}
		want := "AREA_CLOSE_DEADLINE_SECONDS (" + c.deadlineS + " s) must be longer than SUBSYSTEM_TIMEOUT_MS (" + c.timeoutMS + " ms)"
		if !c.ok && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("timeout %s ms, deadline %s s: err = %v, want it to say %q", c.timeoutMS, c.deadlineS, err, want)
		}
	}
}

// The check reads the two variables: a malformed one is reported as itself, and not as a comparison with its zero.
func TestAMalformedTimeoutOrDeadlineIsReportedAloneAndNotAsAComparison(t *testing.T) {
	for _, name := range []string{"SUBSYSTEM_TIMEOUT_MS", "AREA_CLOSE_DEADLINE_SECONDS"} {
		m := full()
		m[name] = "soon"
		_, err := loadConfig(env(m))
		if err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "must be longer than") {
			t.Errorf("%s=soon: err = %v", name, err)
		}
	}
}
