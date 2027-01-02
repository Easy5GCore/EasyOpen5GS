import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  ArchiveRestore,
  CheckCircle2,
  Download,
  HardDriveDownload,
  Trash2,
  Upload,
  XCircle,
} from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import { fmtBytes, fmtRelative, fmtTime } from "@/lib/utils";
import { useDraftSection } from "@/components/layout/PageDrafts";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Confirm,
  Dialog,
  Empty,
  ErrorBox,
  Field,
  Input,
  Spinner,
  Switch,
  Table,
  Td,
  Th,
} from "@/components/ui";
import {
  emptyPassphrase,
  NewPassphraseFields,
  PassphraseInput,
  passphraseProblem,
  RESTORE_KEY,
  uploadFile,
  UploadProgress,
  type RestoreTicket,
} from "./common";
import { MockRestore } from "./MockRestore";
import { RestorePhases } from "./RestoreProgress";
import { ScheduledBackups } from "./ScheduledBackups";
import { SystemTabStack } from "@/components/system/SystemTabStack";
import { withBase } from "@/lib/base";

type BackupInfo = Schemas["BackupInfo"];
type Inspection = Schemas["BackupInspection"];
type Settings = Schemas["BackupSettings"];

// Singular and plural of each count a manifest has.
const countLabels: Record<string, [string, string]> = {
  subscribers: ["subscriber", "subscribers"],
  profiles: ["profile", "profiles"],
  users: ["user", "users"],
  api_tokens: ["API token", "API tokens"],
  suci_keys: ["SUCI key", "SUCI keys"],
  secrets: ["secret", "secrets"],
  plan_versions: ["plan version", "plan versions"],
  audit_entries: ["audit entry", "audit entries"],
  databases: ["database", "databases"],
  files: ["file", "files"],
};

/** fmtCounts shows a backup's counts in words. */
export function fmtCounts(
  c: Record<string, number> | undefined,
  keys: string[],
) {
  if (!c) return "—";
  return (
    keys
      .filter((k) => c[k] !== undefined)
      .map((k) => `${c[k]} ${countLabels[k]?.[c[k] === 1 ? 0 : 1] ?? k}`)
      .join(" · ") || "—"
  );
}

/** BackupTab is System > Backup & restore. */
export function BackupTab() {
  const [restoring, setRestoring] = useState<{ name?: string } | null>(null);
  return (
    <SystemTabStack>
      <Callout tone="info" title="What a full backup holds">
        <ul className="list-disc space-y-0.5 pl-4">
          <li>
            <b>EasyOpen5GS's database</b> (MariaDB{" "}
            <span className="mono">easyopen5gs</span>): users, roles and API
            tokens, the core plan and every version of it, settings and their
            history, the audit log, and the secret store: the SUCI home-network
            private keys and generated passwords, encrypted with the key below.
          </li>
          <li>
            <b>The subscriber database</b> (MongoDB{" "}
            <span className="mono">open5gs</span>, a{" "}
            <span className="mono">mongodump</span> archive): every subscriber
            with its SIM keys (K, OPc), slices, sessions and profiles.
          </li>
          <li>
            <b>Configuration as it is on disk</b>, hand edits included: every
            network function's file in{" "}
            <span className="mono">/etc/open5gs</span> and{" "}
            <span className="mono">/etc/freeDiameter</span>, MongoDB, Chrony,
            BIND, Prometheus and Grafana; the core TLS CA and the Diameter and
            SBI certificates (<span className="mono">/etc/open5gs/tls</span>);
            the SUCI key files; the web UI's certificate.
          </li>
          <li>
            <b>Grafana's database</b> (users, dashboards) and{" "}
            <b>the key-encryption key</b> that opens the secret store, so the
            backup restores onto a new host.
          </li>
        </ul>
        <p className="mt-2">
          It is encrypted with your passphrase (age, scrypt): keep it, and the
          file, as safe as the host itself. Not included: metrics (Prometheus),
          the installed software (install.sh puts it on a new host first) and
          this host's own network settings.
        </p>
      </Callout>
      <ScheduledBackups />
      <MakeBackup />
      <StoredBackups onRestore={(name) => setRestoring({ name })} />
      <Card>
        <CardHeader
          title="Restore from a file"
          className="border-b-0"
          description="A full backup downloaded from this or another EasyOpen5GS. It is checked before anything changes, and this host is backed up first."
          actions={
            <Button onClick={() => setRestoring({})}>
              <Upload className="size-3.5" /> Upload and restore…
            </Button>
          }
        />
      </Card>
      <LastRestore />
      <BackupSettings />
      {restoring && (
        <RestoreDialog
          name={restoring.name}
          onClose={() => setRestoring(null)}
        />
      )}
    </SystemTabStack>
  );
}

function MakeBackup() {
  const qc = useQueryClient();
  const [history, setHistory] = useState(false);
  const [pass, setPass] = useState(emptyPassphrase);
  const [jobId, setJobId] = useState<number>();
  const start = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/backups/full", {
          body: { passphrase: pass.value, include_history: history },
        }),
      ),
    onSuccess: (r) => {
      setJobId(r.job_id);
      setPass(emptyPassphrase);
    },
  });
  const job = useQuery({
    queryKey: ["job", jobId],
    queryFn: () =>
      unwrap(api.GET("/jobs/{id}", { params: { path: { id: jobId! } } })),
    enabled: !!jobId,
    refetchInterval: (q) => (q.state.data?.finished_at ? false : 1500),
  });
  const finished = !!job.data?.finished_at;
  useEffect(() => {
    if (finished) void qc.invalidateQueries({ queryKey: ["backups", "full"] });
  }, [finished, qc]);
  const problem = passphraseProblem(pass);
  const running = !!jobId && !finished;
  const step = job.data?.steps[0];
  return (
    <Card>
      <CardHeader
        title="Make a backup"
        description="Runs as a job while the core keeps working: MariaDB and MongoDB are dumped consistently without stopping any service."
      />
      <div className="space-y-4 px-4 py-4">
        <div className="flex items-start gap-3">
          <Switch
            checked={history}
            onCheckedChange={setHistory}
            label="Include job logs and Overview trends"
          />
          <div className="text-[13px]">
            <p className="font-medium">Include job logs and Overview trends</p>
            <p className="text-xs text-fg-subtle">
              Off by default: the detailed job logs (each step's lines and file
              changes) and the Overview's minute samples are often most of the
              database, and a restore rarely needs them. When off, those tables
              are backed up empty: the job list keeps its entries without their
              logs and the trends start again. Everything else, the audit log,
              the plan versions and the configuration history included, is
              always in the backup.
            </p>
          </div>
        </div>
        <NewPassphraseFields value={pass} onChange={setPass} />
        <ErrorBox error={start.error} />
        {jobId && job.data && (
          <div className="rounded-md border border-line bg-surface-2 px-3 py-2.5 text-[13px]">
            <div className="flex items-center gap-2">
              {!finished ? (
                <Spinner />
              ) : job.data.status === "succeeded" ? (
                <CheckCircle2 className="size-4 text-ok" />
              ) : (
                <XCircle className="size-4 text-err" />
              )}
              <span className="font-medium">
                {!finished
                  ? "Making the backup…"
                  : job.data.status === "succeeded"
                    ? "Backup made"
                    : "The backup failed"}
              </span>
              <Link
                to="/jobs/$id"
                params={{ id: String(jobId) }}
                className="ml-auto text-xs text-accent hover:underline"
              >
                Job {jobId}
              </Link>
            </div>
            {(step?.detail || job.data.error) && (
              <p className="mt-1 text-fg-muted">
                {job.data.error || step?.detail}
              </p>
            )}
          </div>
        )}
        <div className="flex items-center justify-end gap-3">
          {problem && pass.value && (
            <span className="text-xs text-fg-subtle">{problem}</span>
          )}
          <Button
            variant="primary"
            disabled={!!problem || running}
            loading={start.isPending}
            onClick={() => start.mutate()}
          >
            <HardDriveDownload className="size-3.5" /> Make backup
          </Button>
        </div>
      </div>
    </Card>
  );
}

function StoredBackups({ onRestore }: { onRestore: (name: string) => void }) {
  const qc = useQueryClient();
  const list = useQuery({
    queryKey: ["backups", "full"],
    queryFn: () => unwrap(api.GET("/backups/full")),
  });
  const [deleting, setDeleting] = useState<string>();
  const del = useMutation({
    mutationFn: (name: string) =>
      unwrap(
        api.DELETE("/backups/full/{name}", { params: { path: { name } } }),
      ),
    onSuccess: () => {
      setDeleting(undefined);
      void qc.invalidateQueries({ queryKey: ["backups", "full"] });
    },
  });
  return (
    <Card>
      <CardHeader
        title="Backups on this host"
        description="In /var/lib/easyopen5gs-backups, readable by root only. Download them to keep a copy off the host: a backup on the host doesn't survive losing the host."
      />
      <ErrorBox error={list.error ?? del.error} className="m-4" />
      {list.isPending ? (
        <div className="p-4">
          <Spinner />
        </div>
      ) : !list.data?.length ? (
        <Empty title="No backups yet" />
      ) : (
        <Table>
          <thead>
            <tr>
              <Th>Backup</Th>
              <Th>Made</Th>
              <Th>Holds</Th>
              <Th className="text-right">Size</Th>
              <Th />
            </tr>
          </thead>
          <tbody>
            {list.data.map((b) => (
              <BackupRow
                key={b.name}
                b={b}
                onRestore={() => onRestore(b.name)}
                onDelete={() => setDeleting(b.name)}
              />
            ))}
          </tbody>
        </Table>
      )}
      <Confirm
        open={!!deleting}
        onOpenChange={(v) => !v && setDeleting(undefined)}
        title="Delete this backup?"
        danger
        confirmLabel="Delete"
        loading={del.isPending}
        onConfirm={() => deleting && del.mutate(deleting)}
      >
        <p className="mono text-[12.5px]">{deleting}</p>
        <p className="mt-2">
          It is removed from the host. Copies you downloaded are not affected.
        </p>
      </Confirm>
    </Card>
  );
}

function BackupRow({
  b,
  onRestore,
  onDelete,
}: {
  b: BackupInfo;
  onRestore: () => void;
  onDelete: () => void;
}) {
  return (
    <tr>
      <Td>
        <div className="mono text-[12.5px]">{b.name}</div>
        <div className="mt-0.5 flex flex-wrap gap-1.5">
          {b.label === "pre-restore" && (
            <Badge tone="warn">safety copy before a restore</Badge>
          )}
          {b.include_history && <Badge>with job logs</Badge>}
          <span
            className="mono text-[11px] text-fg-subtle"
            title="SHA-256 of the file, to check a downloaded copy"
          >
            sha256 {b.sha256.slice(0, 16)}…
          </span>
        </div>
      </Td>
      <Td className="text-[13px] whitespace-nowrap">
        <div title={fmtTime(b.created)}>{fmtRelative(b.created)}</div>
        <div className="text-xs text-fg-muted">
          {b.created_by || "—"} · {b.easyopen5gs_version}
        </div>
      </Td>
      <Td className="text-[13px]">
        {fmtCounts(b.counts, ["subscribers", "users", "suci_keys", "files"])}
      </Td>
      <Td className="text-right text-[13px] whitespace-nowrap tabular-nums">
        {fmtBytes(b.size)}
      </Td>
      <Td className="text-right whitespace-nowrap">
        <a
          href={withBase(`/api/v1/backups/full/${encodeURIComponent(b.name)}/download`)}
          download={b.name}
          className="inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium hover:bg-surface-3"
        >
          <Download className="size-3.5" /> Download
        </a>
        <Button size="sm" variant="ghost" onClick={onRestore}>
          <ArchiveRestore className="size-3.5" /> Restore…
        </Button>
        <Button
          size="sm"
          variant="ghost"
          aria-label={`Delete ${b.name}`}
          onClick={onDelete}
        >
          <Trash2 className="size-3.5" />
        </Button>
      </Td>
    </tr>
  );
}

function BackupSettings() {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["backup-settings"],
    queryFn: () => unwrap(api.GET("/backup/settings")),
  });
  const [draft, setDraft] = useState<Settings>();
  useEffect(() => {
    if (q.data && !draft) setDraft(q.data);
  }, [q.data, draft]);
  const save = useMutation({
    mutationFn: (s: Settings) =>
      unwrap(api.PUT("/backup/settings", { body: s })),
    onSuccess: (d) => {
      qc.setQueryData(["backup-settings"], d);
      setDraft(d);
    },
  });
  // Saved from the page's bottom bar (Save there saves every changed card).
  useDraftSection(
    "backup-settings",
    draft
      ? {
          title: "Settings",
          dirty: JSON.stringify(draft) !== JSON.stringify(q.data),
          saving: save.isPending,
          save: () => save.mutateAsync(draft),
          discard: () => q.data && setDraft(q.data),
        }
      : undefined,
  );
  if (!draft) return q.error ? <ErrorBox error={q.error} /> : null;
  const num = (k: keyof Settings, v: string) =>
    setDraft({ ...draft, [k]: Math.max(0, Math.floor(Number(v) || 0)) });
  return (
    <Card>
      <CardHeader title="Settings" />
      <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
        <Field
          label="Full backups to keep"
          hint="When a new full backup is made, older ones beyond this many are deleted from the host. 0 keeps all. Safety copies made before a restore don't count: the last two are kept. Default 5."
        >
          <Input
            type="number"
            min={0}
            max={100}
            value={draft.keep_full}
            onChange={(e) => num("keep_full", e.target.value)}
          />
        </Field>
        <Field
          label="Largest upload (MB)"
          hint="The largest backup file that may be uploaded for a restore, in megabytes. Uploads are streamed to disk, still encrypted; the host also needs about eight times the file's size free to verify a full backup. Default 2048 (2 GB)."
        >
          <Input
            type="number"
            min={16}
            max={262144}
            value={draft.upload_limit_mb}
            onChange={(e) => num("upload_limit_mb", e.target.value)}
          />
        </Field>
        <ErrorBox error={save.error} className="sm:col-span-2" />
      </div>
    </Card>
  );
}

function LastRestore() {
  const q = useQuery({
    queryKey: ["last-restore"],
    queryFn: () => unwrap(api.GET("/backups/full/restore/last")),
  });
  const r = q.data?.restore;
  if (!r) return null;
  const tone =
    r.state === "done"
      ? "ok"
      : r.state === "failed" || r.state === "deploy_failed"
        ? "err"
        : "info";
  return (
    <Card>
      <CardHeader
        title="Last restore"
        description={`${r.source.name} (made on ${r.source.hostname}, ${fmtTime(r.source.created)}), restored by ${r.actor} ${fmtRelative(r.started)}.`}
        actions={
          <Badge tone={tone}>
            {
              {
                running: "running",
                awaiting_deploy: "waiting for the redeploy",
                deploying: "redeploying the core",
                done: "done",
                failed: "failed",
                deploy_failed: "restored; redeploy failed",
              }[r.state]
            }
          </Badge>
        }
      />
      <div className="px-4 py-4">
        <RestorePhases status={r} />
      </div>
    </Card>
  );
}

/** RestoreDialog verifies a full backup, shows what it holds, and starts the restore once the host's name is typed. */
function RestoreDialog({
  name,
  onClose,
}: {
  name?: string;
  onClose: () => void;
}) {
  const [file, setFile] = useState<File>();
  const [pass, setPass] = useState("");
  const [progress, setProgress] = useState<[number, number]>();
  const [confirm, setConfirm] = useState("");
  const [upload, setUpload] = useState<string>();
  const inspect = useMutation({
    mutationFn: async (): Promise<Inspection> => {
      let up = upload;
      if (!name && !up) {
        const r = await uploadFile<Schemas["BackupUpload"]>(
          "/backups/full/upload",
          file!,
          (d, t) => setProgress([d, t]),
        );
        up = r.id;
        setUpload(up);
      }
      return unwrap(
        api.POST("/backups/full/inspect", {
          body: name
            ? { name, passphrase: pass }
            : { upload: up, passphrase: pass },
        }),
      );
    },
  });
  const ins = inspect.data;
  const start = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/backups/full/restore", {
          body: {
            stage: ins!.stage,
            passphrase: pass,
            confirm_hostname: confirm.trim(),
          },
        }),
      ),
    onSuccess: (r) => {
      const t: RestoreTicket = {
        id: r.id,
        token: r.token,
        host: ins!.host.hostname,
      };
      sessionStorage.setItem(RESTORE_KEY, JSON.stringify(t));
      // The restore ends every session: follow it on its own page.
      window.location.assign(withBase("/restore"));
    },
  });
  const m = ins?.manifest;
  // A verified backup is held by the agent (staged, encrypted) until it is
  // restored or expires; closing the preview drops it at once.
  const close = () => {
    if (ins && !start.isPending && !start.isSuccess)
      void api.DELETE("/backups/full/inspect/{stage}", {
        params: { path: { stage: ins.stage } },
      });
    onClose();
  };
  return (
    <Dialog
      open
      onOpenChange={(v) => !v && !start.isPending && close()}
      title="Restore a full backup"
      description={
        ins
          ? "Verified. Review what the backup holds before restoring it."
          : "The backup is decrypted and every checksum verified first; nothing on this host changes until you confirm."
      }
      wide
      footer={
        <>
          <Button variant="ghost" disabled={start.isPending} onClick={close}>
            Cancel
          </Button>
          {!ins ? (
            <Button
              variant="primary"
              disabled={(!name && !file) || !pass}
              loading={inspect.isPending}
              onClick={() => inspect.mutate()}
            >
              Open and verify
            </Button>
          ) : (
            <Button
              variant="danger"
              disabled={confirm.trim() !== ins.host.hostname || !pass}
              loading={start.isPending}
              onClick={() => start.mutate()}
            >
              <ArchiveRestore className="size-3.5" /> Restore this backup
            </Button>
          )}
        </>
      }
    >
      <div className="space-y-4">
        <ErrorBox error={inspect.error ?? start.error} />
        {!ins ? (
          <>
            {name ? (
              <Field label="Backup" hint="A backup stored on this host.">
                <p className="mono text-[13px]">{name}</p>
              </Field>
            ) : (
              <Field
                label="Backup file"
                hint="An .easyopen5gs-backup file. It is uploaded to the host's backup directory as it is (encrypted), and deleted after the restore or after a day."
              >
                <Input
                  type="file"
                  accept=".easyopen5gs-backup"
                  onChange={(e) => {
                    setFile(e.target.files?.[0]);
                    setUpload(undefined);
                  }}
                />
              </Field>
            )}
            <PassphraseInput value={pass} onChange={setPass} />
            {inspect.isPending && progress && !upload && (
              <UploadProgress done={progress[0]} total={progress[1]} />
            )}
            {inspect.isPending && (upload || name) && (
              <p className="flex items-center gap-2 text-[13px] text-fg-muted">
                <Spinner /> Decrypting and verifying…
              </p>
            )}
          </>
        ) : (
          <>
            <dl className="grid grid-cols-2 gap-x-6 gap-y-2 text-[13px]">
              <div>
                <dt className="text-fg-muted">Made</dt>
                <dd>
                  {fmtTime(m!.created)} by {m!.created_by || "—"}
                </dd>
              </div>
              <div>
                <dt className="text-fg-muted">On</dt>
                <dd>
                  {m!.hostname}{" "}
                  {ins.host.same_machine ? (
                    <Badge tone="ok">this machine</Badge>
                  ) : (
                    <Badge tone="warn">another machine</Badge>
                  )}
                </dd>
              </div>
              <div>
                <dt className="text-fg-muted">EasyOpen5GS</dt>
                <dd>
                  {m!.easyopen5gs_version}
                  {m!.easyopen5gs_version !== ins.version && (
                    <span className="text-fg-muted">
                      {" "}
                      (this host: {ins.version})
                    </span>
                  )}
                </dd>
              </div>
              <div>
                <dt className="text-fg-muted">Core build</dt>
                <dd>
                  {ins.changes.backup_build || "—"}
                  {ins.changes.backup_build !== ins.changes.host_build && (
                    <span className="text-fg-muted">
                      {" "}
                      (this host: {ins.changes.host_build || "not installed"})
                    </span>
                  )}
                </dd>
              </div>
            </dl>
            <RestorePreview changes={ins.changes} />
            <MockRestore stage={ins.stage} />
            {ins.warnings.length > 0 && (
              <Callout tone="warn" title="Before you restore">
                <ul className="list-disc space-y-1 pl-4">
                  {ins.warnings.map((w) => (
                    <li key={w}>{w}</li>
                  ))}
                </ul>
              </Callout>
            )}
            <div className="max-h-[34vh] overflow-auto rounded-md border border-line">
              <Table>
                <thead>
                  <tr>
                    <Th>Contents</Th>
                    <Th className="text-right">Size</Th>
                    <Th>On restore</Th>
                  </tr>
                </thead>
                <tbody>
                  {m!.contents.map((it) => (
                    <tr key={it.path}>
                      <Td className="text-[12.5px]">
                        <div>
                          <span className="mono">{it.name}</span>{" "}
                          <span className="text-fg-subtle">({it.type})</span>
                        </div>
                        <div className="text-xs text-fg-muted">
                          {it.description}
                          {!!it.schema_only?.length &&
                            ` · without rows: ${it.schema_only.join(", ")}`}
                        </div>
                      </Td>
                      <Td className="text-right text-[12.5px] whitespace-nowrap tabular-nums">
                        {fmtBytes(it.bytes)}
                      </Td>
                      <Td>
                        {it.restore === "keep_host" ? (
                          <Badge>this host's is kept</Badge>
                        ) : (
                          <Badge tone="accent">restored</Badge>
                        )}
                      </Td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            </div>
            <Callout tone="err" title="What happens">
              <ol className="list-decimal space-y-0.5 pl-4">
                <li>
                  This host is backed up first (a safety copy, encrypted the
                  same way: with the passphrase, or to the identity's public
                  key).
                </li>
                <li>
                  The core's network functions, Grafana and easyopen5gs-api
                  stop: UEs lose service and radios disconnect for a few
                  minutes. MariaDB and MongoDB keep running.
                </li>
                <li>
                  EasyOpen5GS's database, the subscriber database (MongoDB's{" "}
                  <span className="mono">open5gs</span> is replaced as a whole),
                  the files and the key are replaced with the backup's, and the
                  services start again.
                </li>
                <li>
                  The restored core plan is redeployed through the usual checks:
                  every configuration file is rendered again (hand edits are
                  kept), the SUCI key files are written from the restored secret
                  store and the network functions restart. Network settings are
                  not changed: if the backup's differ, they wait on the Network
                  page.
                </li>
                <li>
                  Everyone is signed out; sign in with the backup's users.
                </li>
              </ol>
            </Callout>
            <Field
              label={`Type this host's name, ${ins.host.hostname}, to confirm`}
              hint="A restore replaces this host's data: typing its name makes sure you are on the host you mean."
            >
              <Input
                className="mono"
                autoComplete="off"
                spellCheck={false}
                value={confirm}
                onChange={(e) => setConfirm(e.target.value)}
              />
            </Field>
          </>
        )}
      </div>
    </Dialog>
  );
}

/** RestorePreview shows what a restore changes on this host: the databases' counts against the host's now, and the files it adds or replaces. */
function RestorePreview({ changes: c }: { changes: Inspection["changes"] }) {
  const [showFiles, setShowFiles] = useState(false);
  return (
    <div className="space-y-2">
      <p className="text-[13px] font-medium">What changes on this host</p>
      <div className="overflow-auto rounded-md border border-line">
        <Table>
          <thead>
            <tr>
              <Th>Holds</Th>
              <Th className="text-right">This host now</Th>
              <Th className="text-right">After the restore</Th>
            </tr>
          </thead>
          <tbody>
            {c.counts.map((n) => (
              <tr key={n.key}>
                <Td className="text-[12.5px]">{n.label}</Td>
                <Td className="text-right text-[12.5px] tabular-nums">
                  {n.host < 0 ? "—" : n.host}
                </Td>
                <Td className="text-right text-[12.5px] tabular-nums">
                  {n.backup < 0 ? "—" : n.backup}{" "}
                  {n.backup >= 0 && n.host >= 0 && n.backup !== n.host && (
                    <Badge tone={n.backup < n.host ? "warn" : "accent"}>
                      {n.backup > n.host ? "+" : ""}
                      {n.backup - n.host}
                    </Badge>
                  )}
                </Td>
              </tr>
            ))}
          </tbody>
        </Table>
      </div>
      <p className="text-[12.5px] text-fg-muted">
        Files: <b>{c.files_added}</b> added, <b>{c.files_changed}</b> replaced,{" "}
        {c.files_unchanged} already identical (left alone)
        {c.files_kept > 0 && <>, {c.files_kept} kept as this host has them</>}
        {c.files_removed > 0 && (
          <>
            , <b>{c.files_removed}</b> removed (SUCI key files of keys the
            backup doesn't have)
          </>
        )}
        . Other files on this host that the backup lacks are left as they are.
        {c.restart.length > 0 && (
          <>
            {" "}
            Restarted for their restored configuration:{" "}
            <span className="mono">{c.restart.join(", ")}</span>.
          </>
        )}
        {c.paths.length > 0 && (
          <>
            {" "}
            <button
              type="button"
              className="text-accent hover:underline"
              onClick={() => setShowFiles(!showFiles)}
            >
              {showFiles ? "Hide" : "Show"} the {c.paths.length} file
              {c.paths.length === 1 ? "" : "s"}
            </button>
          </>
        )}
      </p>
      {showFiles && (
        <ul className="mono max-h-40 overflow-auto rounded-md border border-line bg-surface-2 px-3 py-2 text-[12px]">
          {c.paths.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      )}
    </div>
  );
}
