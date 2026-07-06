package generate

import (
	"os"
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

// TestDefaultCronJobs_Allowlist proves the MVP allowlist carries exactly the
// two OMS jobs load-bearing for local dev (order-advancing state-machine
// checks) — not the suite's full config/Zed/cronjobs set, which includes
// jobs (backups, external feeds, production-scale batch cleanup) that are
// out of scope for a local stack.
func TestDefaultCronJobs_Allowlist(t *testing.T) {
	if len(DefaultCronJobs) != 2 {
		t.Fatalf("got %d default cron jobs, want 2: %+v", len(DefaultCronJobs), DefaultCronJobs)
	}
	names := map[string]bool{}
	for _, j := range DefaultCronJobs {
		names[j.Name] = true
		if j.Schedule != "* * * * *" {
			t.Errorf("job %q schedule = %q, want every minute", j.Name, j.Schedule)
		}
	}
	for _, want := range []string{"oms:check-condition", "oms:check-timeout"} {
		if !names[want] {
			t.Errorf("DefaultCronJobs missing %q: %+v", want, DefaultCronJobs)
		}
	}
}

func TestCrontab_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := Crontab(c, DefaultCronJobs)
	golden := "testdata/crontab.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("crontab mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// TestCrontab_DeterministicRegardlessOfInputOrder proves output never
// depends on the caller's slice order, since a Go map-derived or
// hand-edited jobs slice carries no ordering guarantee of its own.
func TestCrontab_DeterministicRegardlessOfInputOrder(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	forward := []CronJob{
		{Name: "oms:check-condition", Schedule: "* * * * *"},
		{Name: "oms:check-timeout", Schedule: "* * * * *"},
	}
	reversed := []CronJob{
		{Name: "oms:check-timeout", Schedule: "* * * * *"},
		{Name: "oms:check-condition", Schedule: "* * * * *"},
	}
	got1 := Crontab(c, forward)
	got2 := Crontab(c, reversed)
	if got1 != got2 {
		t.Errorf("Crontab output depends on input order:\nforward:\n%s\nreversed:\n%s", got1, got2)
	}
}

// TestCrontab_StoreFallback proves a job's explicit Store always wins, and an
// unset Store falls back to the deploy config's default store.
func TestCrontab_StoreFallback(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	jobs := []CronJob{
		{Name: "job-explicit-store", Schedule: "* * * * *", Store: "AT"},
		{Name: "job-default-store", Schedule: "* * * * *"},
	}
	got := Crontab(c, jobs)
	if !strings.Contains(got, "APPLICATION_STORE=AT vendor/bin/console job-explicit-store") {
		t.Errorf("explicit store not honoured:\n%s", got)
	}
	if !strings.Contains(got, "APPLICATION_STORE="+c.DefaultStore()+" vendor/bin/console job-default-store") {
		t.Errorf("empty store did not fall back to deploy default (%s):\n%s", c.DefaultStore(), got)
	}
}

// TestCrontab_CommandFallsBackToName proves a job with no explicit Command
// runs its Name as the console command — DefaultCronJobs relies on this.
func TestCrontab_CommandFallsBackToName(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := Crontab(c, []CronJob{{Name: "oms:check-timeout", Schedule: "*/5 * * * *"}})
	want := "*/5 * * * * APPLICATION_STORE=" + c.DefaultStore() + " vendor/bin/console oms:check-timeout\n"
	if !strings.Contains(got, want) {
		t.Errorf("Crontab = %q, want line %q", got, want)
	}
}
