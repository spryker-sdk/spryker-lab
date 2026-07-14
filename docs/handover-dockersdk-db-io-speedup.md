# Handover: DB I/O on macOS — a 600s → 5.7s `setup:init-db`

**Audience:** the Spryker DockerSDK team.
**From:** the `spryker-lab` effort (a Go-based DockerSDK replacement for *local* dev).
**What this is:** a self-contained writeup of a database-I/O discovery and the generalizable rule behind it. You do not need to know lab's internals to act on it.

---

## TL;DR

While building "golden" data snapshots, we ran a full Spryker `install` with the MariaDB data dir bind-mounted to the macOS host. `setup:init-db` (which creates ~494 InnoDB tables for a full suite) is fsync-heavy, and on a host bind mount macOS Docker pays a per-`fsync` penalty that made it **exceed the install's 600s per-command timeout** and abort.

Moving the DB data dir onto a **native Docker volume** for the duration of the write-heavy work fixed it outright:

| Metric | Host bind mount | Native Docker volume |
|---|---|---|
| `setup:init-db` | 600s → **timeout / abort** (494 tables created when killed, not hung) | **5.68s** |
| Full `install` + publish | never got past init-db | **673s** end-to-end |

The general rule: **a live DB's data dir must live on a native container volume — never a host bind or a synced path.** This is exactly what DockerSDK already does in normal operation. The failure only appeared because our snapshot mechanism needed the data on the host, and we naively put the *live* DB there to get it. The fix decouples the two.

---

## The symptom

- `lab install` (a real Spryker `install -r docker`) aborted inside `setup:init-db`.
- The process was **not hung**: inspection showed it had already created 494 InnoDB tables when it was killed. It was just slow — each table-create fsync was crawling.
- The kill came from Spryker's own install machinery: `CommandLineExecutable::DEFAULT_TIMEOUT_IN_SECONDS` (600s) is the per-command process timeout for install steps. It is overridable only via the install recipe's `command-timeout:`. So a slow-enough `setup:init-db` reliably trips it.

## Root cause: virtiofs fsync cost on the DB bind mount

- We ran the build stack with the MariaDB data dir **bind-mounted to the host**: `~/.lab/scratch/<ver>/db` → `/var/lib/mysql`.
- On macOS, Docker's host-filesystem passthrough — **OrbStack VirtioFS** or **Docker Desktop's gRPC-FUSE** — pays a heavy penalty **per `fsync`**. Every durable write crosses the VM→host boundary synchronously.
- `setup:init-db` creating ~494 tables is a burst of DDL, each with its own fsync-durable metadata writes. Under that fsync-per-write tax the step slowed past 600s and got killed.
- **Why the bind mount was there at all** (the trap): our snapshot mechanism CoW-clones (APFS `clonefile`) the *physical* MariaDB data dir from the host into a golden store. So the data "had to" live on the host — and we let the *live* install write straight through the host FS to satisfy that. That is the anti-pattern.

Note this is **not** fixed by picking a faster Docker runtime. OrbStack's VirtioFS is genuinely fast for source-code *read* patterns, but a live database's *write* pattern (many small fsync-durable writes) is the pathological case for any host passthrough.

## The fix: native volume during the write, export at rest

A build-only mode (`LAB_DATA_VOLUMES=1`) that separates *where the DB runs* from *how it gets persisted*:

1. **Run on a native volume.** During the build, the four data-dir sidecars (`db`, `session`, `key_value_store`, `os`) back onto **native Docker volumes** instead of the host bind. The install/publish then write at VM-native ext4 speed — no virtiofs per-fsync tax.
   - In code, this is a single switch: `dataDirMount()` renders `db_data:/var/lib/mysql` (named volume) instead of `/host/path/db:/var/lib/mysql` (bind) when `useDataVolumes` is set. Only the golden BUILD passes it; normal/seeded `up` keeps the host bind.
2. **Quiesce.** Stop the stack with a generous shutdown timeout so buffers/translogs flush and each volume holds a cleanly shut-down, consistent data dir.
3. **Export once, in bulk.** A throwaway helper container copies each volume onto the host in one sequential pass:
   ```
   docker run --rm -v <project>_<store>_data:/src:ro -v $SCRATCH/<store>:/dst alpine sh -c 'cp -a /src/. /dst/'
   ```
   One large sequential copy is cheap on virtiofs — it is the *many small fsync-durable random writes* of a live DB that are expensive, not bulk streaming.
4. **Snapshot unchanged.** The existing APFS-CoW clone from the host into the golden store then runs exactly as before.

The key idea: **write every transaction through the host FS just so you can snapshot it later" is the mistake.** Write fast on a native volume; pay the host-FS cost once, at rest, in a single bulk copy.

## Measurements (this build, full Spryker suite)

| Stage | Result |
|---|---|
| `setup:init-db` | 600s timeout → **5.68s** |
| Full `install` + publish | **673s** total, completes end-to-end |
| Snapshot CoW copy of all four data dirs | **1s** (APFS `clonefile`) |
| Resulting golden set | 536 MB; seeds a fully-serving stack in **~20s** |

## What DockerSDK should take from this

DockerSDK's *current* design is already correct here — this is a validation of it, plus a caution and a technique:

1. **Keep the DB on a Docker volume. Never a bind or a synced path.** DockerSDK already does this. The measurements above quantify the cost of getting it wrong: a step that runs in seconds on a volume can blow past the 600s install timeout on a macOS bind.
2. **mutagen is for CODE, not DB data.** Mutagen-syncing the *project source* (host IDE ↔ container) is right — source is read-heavy and edited on the host. A database's data dir is the opposite workload; it must stay on a native volume, out of any sync/bind path. Do not let a "sync everything for convenience" impulse pull the DB data dir into a synced tree.
3. **Decouple "where the DB runs" from "how you persist/snapshot it."** If a workflow needs DB data on the host (backup, snapshot, seed export), run the DB on a native volume and **export at rest** with one bulk copy — never route live transactions through the host FS to keep the files host-visible.
4. **This is runtime-independent.** It reproduces on both OrbStack (VirtioFS) and Docker Desktop (gRPC-FUSE). Recommending OrbStack for its fast source-read path is fine; it does **not** make a bind-mounted live DB acceptable.
5. **If a bind-mounted DB is ever unavoidable, raise `command-timeout:` in the install recipe** so `setup:init-db` doesn't get killed mid-DDL — but treat that as a workaround, not a fix. The real fix is the volume.

## How to verify on your own setup

On a macOS host, with a full-suite Spryker checkout:

1. **Reproduce the slow path.** Point the MariaDB data dir at a host bind mount (`-v /some/host/path:/var/lib/mysql`) and run a full `install`. Watch `setup:init-db`: it will crawl and, on a slow-enough host, get killed at 600s with ~494 tables already created (check `SHOW TABLES` / the data dir — it is progressing, not hung).
2. **Switch to a native volume.** Change only that mount to a named volume (`-v db_data:/var/lib/mysql`), nothing else, and re-run. `setup:init-db` should complete in single-digit seconds.
3. **Confirm it's the write pattern, not size.** After the volume run, `docker run --rm -v db_data:/src:ro -v /host/dst:/dst alpine cp -a /src/. /dst/` — the one-shot bulk export finishes fast, proving virtiofs is fine for sequential streaming and the earlier cost was purely the live DB's fsync-per-write pattern.
4. **Cross-check the runtime.** Repeat step 1 under both OrbStack and Docker Desktop — both exhibit the penalty, confirming it is host-passthrough-inherent, not a runtime bug.

---

### Source references (in `spryker-lab`, for the curious)

- `scripts/snapshot/build-golden.sh` — the `LAB_DATA_VOLUMES=1` up call and the "export build data volumes" step (steps 1, 5b).
- `internal/generate/compose.go` — `dataDirMount()` / `dataDirVolumeName()`, the bind-vs-volume switch.
- `internal/generate/mariadb.go` — the MariaDB tuning (`innodb_flush_log_at_trx_commit=2`, `innodb_log_file_size=256M`, etc.) mirrored from DockerSDK, which helps import throughput but does *not* on its own rescue a bind-mounted `init-db`.
