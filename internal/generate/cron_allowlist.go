package generate

// CronJob is one supercronic-scheduled entry: a `vendor/bin/console` command
// run on a crontab schedule, under a specific store.
type CronJob struct {
	Name     string // console command name, e.g. "oms:check-condition"; also what `lab jobs run <name>` matches on
	Schedule string // 5-field crontab schedule, e.g. "* * * * *"
	Command  string // full argument list passed to vendor/bin/console; defaults to Name when empty
	Store    string // APPLICATION_STORE this job runs under; left empty in DefaultCronJobs and resolved by Crontab (deploy.Config.DefaultStore()) at generation time
}

// DefaultCronJobs is the hand-maintained MVP scheduler allowlist: extending
// the schedule means editing this one file (a config change, not a code
// change), not walking the suite.
//
// This is deliberately NOT derived from the suite's own
// config/Zed/cronjobs/jenkins.php. That file is PHP building `$jobs[]`
// arrays with environment conditionals (per deploy stage) and shell-wrapper
// prefixes around each command — parsing that from Go is disproportionate to
// what Lab's local dev loop needs, which is exactly the documented fallback
// case: a hand-maintained default set instead. OMS's condition/timeout
// checks are the two jobs load-bearing for everyday local dev (without them
// orders never advance through state machines); every other suite cron job
// only makes sense against real infrastructure (backups, external feeds,
// batch cleanup on production-scale data) and is out of scope for a local
// stack.
var DefaultCronJobs = []CronJob{
	{Name: "oms:check-condition", Schedule: "* * * * *"},
	{Name: "oms:check-timeout", Schedule: "* * * * *"},
}
