import { lazy, Suspense, useEffect, useMemo, useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CheckCircle2, Play, RefreshCw, TriangleAlert } from "lucide-react";
import {
  api,
  unwrap,
  type CorePreview,
  type CorePreviewFile as PreviewFile,
  type CoreProblem as Problem,
  type CoreRisk,
  type CoreSite as Site,
  type CoreUnitAction as PreviewUnit,
} from "@/lib/api";
import { countdown, markChangeMine } from "@/lib/history";
import { listenerTerm, nfInfo, stepOfField, type WizardStep } from "@/lib/core";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Dialog,
  ErrorBox,
  Spinner,
  Table,
  Td,
  Th,
} from "@/components/ui";
import { JobSteps, JobSummary, useJob } from "@/components/config/JobProgress";
import { ComponentDraftsCallout } from "@/components/config/StaleDraft";
import { TermBadge } from "@/components/core/parts";
import { PLMNReviewCard } from "@/components/core/ExtraPLMNs";

// The review and deploy steps of the core setup: what deploying the saved
// draft writes (POST /core/preview), what it does to the host network and
// to each Open5GS service, then the deployment job (POST /core/deploy).
// Modelled on EasyIMS's SiteDeploy.

const DiffViewer = lazy(() =>
  import("@/components/monaco/editors").then((m) => ({
    default: m.DiffViewer,
  })),
);

const statusTone = {
  new: "info",
  changed: "warn",
  unchanged: "neutral",
  delete: "err",
} as const;

const statusLabel: Record<string, string> = {
  new: "new",
  changed: "changed",
  unchanged: "unchanged",
  delete: "removed",
};

const actionTone = {
  restart: "warn",
  reload: "info",
  reapply: "neutral",
  start: "info",
  stop: "err",
  none: "neutral",
} as const;

const actionLabel: Record<string, string> = {
  restart: "restart",
  reload: "reload",
  reapply: "re-applied",
  start: "start",
  stop: "stop",
  none: "keeps running",
};

// What a deployment does with the admin's own edits of a file.
const editsLabel: Record<string, string> = {
  kept: "your edits kept",
  merged: "your edits merged",
  conflict: "conflicts with your edits",
  overwrite: "replaces your edits",
};

const stepTitle: Record<WizardStep, string> = {
  core: "Core",
  networking: "Networking",
  dnns: "Data networks",
  ims: "EasyIMS",
  review: "Review",
  deploy: "Deploy",
};

/** The display name of a unit: open5gs-mmed.service → MME. */
export function unitName(unit: string): string {
  const m = /^open5gs-(\w+?)d\.service$/.exec(unit);
  if (m) return nfInfo(m[1]).title;
  return unit.replace(/\.service$/, "");
}

function listNames(names: string[]): string {
  if (names.length <= 1) return names.join("");
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
}

const controlUnits = /open5gs-(mme|amf)d/;
const userUnits = /open5gs-(sgwc|sgwu|smf|upf)d/;

/** planSentence says what deploying does to the services, and to phones attached now. */
export function planSentence(units: PreviewUnit[]): string {
  const named = (a: string) =>
    units.filter((u) => u.action === a).map((u) => unitName(u.unit));
  const parts: string[] = [];
  const start = named("start");
  const restart = named("restart");
  const stop = named("stop");
  if (start.length) parts.push(`starts ${listNames(start)}`);
  if (restart.length) parts.push(`restarts ${listNames(restart)}`);
  if (stop.length) parts.push(`stops ${listNames(stop)}`);
  if (!parts.length) return "No service changes: phones stay attached.";
  const restarted = units.filter(
    (u) => u.action === "restart" || u.action === "stop",
  );
  const notes: string[] = [];
  if (restarted.some((u) => controlUnits.test(u.unit)))
    notes.push("phones attached through a restarted MME or AMF attach again");
  if (restarted.some((u) => userUnits.test(u.unit)))
    notes.push(
      "data sessions through a restarted gateway drop and are set up again",
    );
  if (restarted.some((u) => u.unit === "easyopen5gs-speedtest.service"))
    notes.push("a speed test running on a phone is cut short (the core itself is not touched)");
  return `It ${parts.join(", ")}; every other service keeps running.${
    notes.length ? ` While it runs, ${notes.join(", and ")}.` : ""
  }`;
}

/** ProblemList lists problems, each with a link to the wizard step that fixes it. */
/** draftProblemsTitle heads the saved draft's problem banner. */
export function draftProblemsTitle(problems: Problem[]): string {
  const errors = problems.filter((p) => p.severity === "error").length;
  const n = new Set(problems.map((p) => p.message)).size;
  if (errors > 0) return `The saved draft has ${errors === 1 ? "an error" : `${errors} errors`}`;
  return `The saved draft has ${n === 1 ? "a warning" : `${n} warnings`}`;
}

export function ProblemList({
  problems,
  goStep,
}: {
  problems: Problem[];
  goStep?: (s: WizardStep) => void;
}) {
  return (
    <ul className="list-disc space-y-0.5 pl-5">
      {problems.filter((p, i) => problems.findIndex((q) => q.message === p.message) === i).map((p, i) => {
        const step = stepOfField(p.field);
        return (
          <li key={i}>
            {p.message}
            {goStep && (
              <>
                {" "}
                <button
                  type="button"
                  className="text-[12px] text-accent hover:underline"
                  onClick={() => goStep(step)}
                >
                  Fix in {stepTitle[step]}
                </button>
              </>
            )}
          </li>
        );
      })}
    </ul>
  );
}

/**
 * ReviewStep renders the saved draft (POST /core/preview) and shows the
 * problems, the network change, the listeners, the files and the services
 * plan; the Deploy button asks for the risks to be acknowledged first.
 */
export function ReviewStep({
  canDeploy,
  deploying,
  onDeploy,
  error,
  goStep,
  deployed,
  site,
}: {
  canDeploy: boolean;
  deploying: boolean;
  onDeploy: (acknowledged: string[], overwrite: string[]) => void;
  error?: unknown;
  goStep: (s: WizardStep) => void;
  deployed: boolean;
  /** The saved draft, for the PLMN card. */
  site?: Site;
}) {
  // Files whose conflicting hand edits the rendering replaces (asked per file).
  const [overwrite, setOverwrite] = useState<string[]>([]);
  const preview = useMutation({
    mutationFn: (ow: string[]) =>
      unwrap(api.POST("/core/preview", { body: { overwrite: ow } })),
  });
  const [open, setOpen] = useState<PreviewFile & { group: string }>();
  const [confirm, setConfirm] = useState(false);
  const [acked, setAcked] = useState<string[]>([]);
  const [allListeners, setAllListeners] = useState(false);
  const [allFiles, setAllFiles] = useState(false);
  const [allUnits, setAllUnits] = useState(false);
  useEffect(() => {
    preview.mutate(overwrite);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [overwrite]);
  const p: CorePreview | undefined = preview.data;
  const problems = p?.problems ?? [];
  const errors = problems.filter((x) => x.severity === "error");
  const warnings = problems.filter((x) => x.severity !== "error");
  const risks = p?.network.risks ?? [];
  const files = useMemo(
    () => [
      ...(p?.files ?? []).map((f) => ({ ...f, group: "Open5GS" })),
      ...(p?.network.files ?? []).map((f) => ({ ...f, group: "Host network" })),
    ],
    [p],
  );
  const counts = useMemo(() => {
    const c: Record<string, number> = {
      new: 0,
      changed: 0,
      unchanged: 0,
      delete: 0,
    };
    files.forEach((f) => (c[f.status] = (c[f.status] ?? 0) + 1));
    return c;
  }, [files]);
  const listeners = p?.listeners ?? [];
  const ranListeners = listeners.filter((l) => l.external);
  const shownListeners = allListeners
    ? [...ranListeners, ...listeners.filter((l) => !l.external)]
    : ranListeners;
  const changedFiles = files.filter((f) => f.status !== "unchanged");
  const shownFiles = allFiles ? files : changedFiles;
  const units = p?.units ?? [];
  // Routine re-applies (kernel settings, the NAT, the DNS check) happen on
  // every deployment and change nothing: they do not count as acted.
  const actedUnits = units.filter((u) => u.action !== "none" && u.action !== "reapply");
  const shownUnits = allUnits ? units : actedUnits;
  const unacked = risks.filter((r) => !acked.includes(r.id));
  // A deployed core whose files, services and network all match this
  // draft: deploying would change nothing.
  const nothing =
    deployed &&
    changedFiles.length === 0 &&
    actedUnits.length === 0 &&
    risks.length === 0;
  const blocked = !canDeploy
    ? "Deploying needs the config.write permission and all prerequisites installed."
    : errors.length
      ? "Fix the problems above first."
      : nothing
        ? "Nothing to deploy: every file, service and network setting already matches this draft."
        : unacked.length
          ? "Acknowledge the network changes above first."
          : "";

  return (
    <div className="space-y-4">
      <ErrorBox error={preview.error} />
      {preview.isPending && (
        <Card className="flex items-center gap-3 px-4 py-6 text-[13px] text-fg-muted">
          <Spinner /> Rendering the Open5GS configuration and reading the live
          files…
        </Card>
      )}
      {p && !preview.isPending && (
        <>
          {errors.length > 0 && (
            <Callout
              tone="err"
              title={`${errors.length === 1 ? "A problem stops" : `${errors.length} problems stop`} the deployment`}
            >
              <ProblemList problems={errors} goStep={goStep} />
            </Callout>
          )}
          {warnings.length > 0 && (
            <Callout tone="warn" title="Worth checking">
              <ProblemList problems={warnings} goStep={goStep} />
            </Callout>
          )}
          {errors.length === 0 && warnings.length === 0 && (
            <Callout tone="ok" title="The settings check out">
              Nothing in the draft conflicts with this host.
              {nothing
                ? " It also matches what is deployed, so there is nothing to deploy."
                : " Read what changes below, then deploy."}
            </Callout>
          )}
          <ComponentDraftsCallout drafts={p.component_drafts} />

          <Card>
            <CardHeader
              title="Network"
              description="What deploying changes on this host's network: addresses it adds, the routing it sets up and the UE NAT."
              actions={
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => preview.mutate(overwrite)}
                >
                  <RefreshCw className="size-3.5" /> Re-check
                </Button>
              }
            />
            <ul className="space-y-1 px-4 py-3 text-[13px]">
              {(p.network.summary ?? []).map((s, i) => (
                <li key={i} className="flex gap-2">
                  <CheckCircle2 className="mt-0.5 size-3.5 shrink-0 text-accent" />
                  <span>{s}</span>
                </li>
              ))}
              {!(p.network.summary ?? []).length && (
                <li className="text-fg-muted">No network change.</li>
              )}
            </ul>
            {risks.length > 0 && (
              <RiskList risks={risks} acked={acked} setAcked={setAcked} />
            )}
          </Card>
          <PLMNReviewCard site={site} />

          <Card>
            <CardHeader
              title="Listeners"
              description={`The sockets the network functions open once deployed: ${ranListeners.length} RAN-facing, where your eNodeBs and gNodeBs connect, and ${listeners.length - ranListeners.length} internal ones between the functions.`}
            />
            <Table>
              <thead>
                <tr>
                  <Th>Function</Th>
                  <Th>Interface</Th>
                  <Th>Protocol</Th>
                  <Th>Address</Th>
                  <Th />
                </tr>
              </thead>
              <tbody>
                {shownListeners.map((l, i) => (
                  <tr key={i}>
                    <Td>
                      <span className="font-medium">{nfInfo(l.nf).title}</span>
                    </Td>
                    <Td>
                      <TermBadge term={listenerTerm(l.nf, l.role, l.ran)} />
                    </Td>
                    <Td className="mono text-[12.5px] text-fg-muted">
                      {l.proto.toUpperCase()} {l.port}
                    </Td>
                    <Td className="mono text-[12.5px]">{l.address}</Td>
                    <Td className="text-right">
                      {l.external && <Badge tone="accent">RAN-facing</Badge>}
                    </Td>
                  </tr>
                ))}
              </tbody>
            </Table>
            <ShowMore
              open={allListeners}
              onToggle={() => setAllListeners((v) => !v)}
              more={`Show the ${listeners.length - ranListeners.length} internal listeners`}
              less="Show only the RAN-facing listeners"
              hidden={listeners.length === ranListeners.length}
            />
          </Card>

          <Card>
            <CardHeader
              title="Files"
              description={`${counts.new} new · ${counts.changed} changed · ${counts.unchanged} unchanged${counts.delete ? ` · ${counts.delete} removed` : ""}. Click a file to compare it with what is on the host now. The current files are kept in the history and put back if the deployment fails.`}
            />
            {shownFiles.length > 0 && (
              <Table>
                <thead>
                  <tr>
                    <Th>File</Th>
                    <Th>Part</Th>
                    <Th>Status</Th>
                  </tr>
                </thead>
                <tbody>
                  {shownFiles.map((f) => (
                    <tr
                      key={f.group + f.path}
                      className="cursor-pointer hover:bg-surface-2"
                      onClick={() => setOpen(f)}
                    >
                      <Td className="mono text-[12.5px]">{f.path}</Td>
                      <Td className="text-[12.5px] text-fg-muted">{f.group}</Td>
                      <Td>
                        <Badge
                          tone={
                            statusTone[f.status as keyof typeof statusTone] ??
                            "neutral"
                          }
                        >
                          {statusLabel[f.status] ?? f.status}
                        </Badge>
                        {"edits" in f && f.edits && (
                          <span className="ml-1.5 inline-flex items-center gap-1.5">
                            <Badge
                              tone={
                                f.edits === "conflict"
                                  ? "err"
                                  : f.edits === "overwrite"
                                    ? "warn"
                                    : "ok"
                              }
                            >
                              {editsLabel[f.edits] ?? f.edits}
                            </Badge>
                            {(f.edits === "conflict" ||
                              f.edits === "overwrite") && (
                              <Button
                                size="sm"
                                variant="ghost"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setOverwrite((o) =>
                                    o.includes(f.path)
                                      ? o.filter((x) => x !== f.path)
                                      : [...o, f.path],
                                  );
                                }}
                              >
                                {overwrite.includes(f.path)
                                  ? "Keep my edits"
                                  : "Replace my edits"}
                              </Button>
                            )}
                          </span>
                        )}
                      </Td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
            {changedFiles.length === 0 && !allFiles && (
              <p className="px-4 py-3 text-[12.5px] text-fg-muted">
                No file changes: every file already matches this draft.
              </p>
            )}
            <ShowMore
              open={allFiles}
              onToggle={() => setAllFiles((v) => !v)}
              more={`Show the ${counts.unchanged} unchanged files`}
              less="Show only the files that change"
              hidden={counts.unchanged === 0}
            />
          </Card>

          <Card>
            <CardHeader
              title="Services"
              description={`What deploying does to each Open5GS service, in the order it happens. ${planSentence(units)}`}
            />
            {shownUnits.length > 0 && (
              <Table>
                <thead>
                  <tr>
                    <Th>Service</Th>
                    <Th>Action</Th>
                    <Th>Why</Th>
                  </tr>
                </thead>
                <tbody>
                  {shownUnits.map((u) => (
                    <tr key={u.unit}>
                      <Td>
                        <div className="text-[13px]">{unitName(u.unit)}</div>
                        <div className="mono text-[11.5px] text-fg-subtle">
                          {u.unit}
                        </div>
                      </Td>
                      <Td>
                        <Badge
                          tone={
                            actionTone[u.action as keyof typeof actionTone] ??
                            "neutral"
                          }
                        >
                          {actionLabel[u.action] ?? u.action}
                        </Badge>
                      </Td>
                      <Td className="text-[12.5px] text-fg-muted">
                        {u.reason}
                      </Td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
            <ShowMore
              open={allUnits}
              onToggle={() => setAllUnits((v) => !v)}
              more={`Show the ${units.length - actedUnits.length} services that keep running`}
              less="Show only the services that change"
              hidden={units.length === actedUnits.length}
            />
          </Card>

          <ErrorBox error={error} />
          <div className="flex flex-wrap items-center justify-end gap-3">
            {blocked && (
              <span className="text-[12.5px] text-fg-muted">{blocked}</span>
            )}
            <Button
              variant="primary"
              disabled={!!blocked}
              loading={deploying}
              onClick={() => setConfirm(true)}
            >
              <Play className="size-4" /> Deploy
            </Button>
          </div>
        </>
      )}
      <Dialog
        open={!!open}
        onOpenChange={(v) => !v && setOpen(undefined)}
        title={open?.path}
        description={
          open
            ? `${open.group} · ${statusLabel[open.status] ?? open.status}`
            : undefined
        }
        full
      >
        {open && (
          <div className="h-[70vh]">
            <Suspense fallback={<Spinner />}>
              <DiffViewer
                original={open.original}
                modified={open.modified}
                language={open.language}
                path={open.path}
              />
            </Suspense>
          </div>
        )}
      </Dialog>
      <Dialog
        open={confirm}
        onOpenChange={setConfirm}
        title={deployed ? "Deploy the changed core?" : "Deploy the core?"}
        description={[
          "Writes the files above and applies the network change.",
          planSentence(units),
        ].join(" ")}
        footer={
          <>
            <Button variant="ghost" onClick={() => setConfirm(false)}>
              Cancel
            </Button>
            <Button
              variant="primary"
              onClick={() => {
                setConfirm(false);
                onDeploy(
                  acked.filter((id) => risks.some((r) => r.id === id)),
                  overwrite,
                );
              }}
            >
              Deploy
            </Button>
          </>
        }
      >
        <p className="text-[13px] text-fg-muted">
          If any step fails, the previous files and addresses are put back and
          the services it touched are restarted with them.
        </p>
      </Dialog>
    </div>
  );
}

/** Risks that can cut this host off: each confirmed on its own. */
const majorRisks = new Set(["takeover", "mgmt-interface"]);

/**
 * RiskList asks to acknowledge the network change's risks. The ones that
 * can cut this host off (a netplan takeover, a management interface change)
 * each get a checkbox; the routing and address notes (one per advertised
 * /32 in L3) are one group with a single "Acknowledge all".
 */
function RiskList({
  risks,
  acked,
  setAcked,
}: {
  risks: CoreRisk[];
  acked: string[];
  setAcked: (fn: (a: string[]) => string[]) => void;
}) {
  const major = risks.filter((r) => majorRisks.has(r.id));
  const minor = risks.filter((r) => !majorRisks.has(r.id));
  const [open, setOpen] = useState(minor.length <= 3);
  const allMinor = minor.length > 0 && minor.every((r) => acked.includes(r.id));
  const toggle = (ids: string[], on: boolean) =>
    setAcked((a) =>
      on ? [...new Set([...a, ...ids])] : a.filter((x) => !ids.includes(x)),
    );
  return (
    <div className="space-y-2.5 border-t border-line bg-warn-soft/40 px-4 py-3 text-[13px]">
      <p className="flex items-start gap-1.5 font-medium text-warn">
        <TriangleAlert className="mt-0.5 size-4 shrink-0" />
        <span>
          This network change can interrupt traffic or cut this host off.
          Acknowledge it to deploy; after the deploy you have 3 minutes to keep
          it, or it is reverted by itself.
        </span>
      </p>
      {major.map((r) => (
        <label key={r.id} className="flex cursor-pointer items-start gap-2">
          <input
            type="checkbox"
            className="mt-0.5"
            checked={acked.includes(r.id)}
            onChange={(e) => toggle([r.id], e.target.checked)}
          />
          <span>{r.message}</span>
        </label>
      ))}
      {minor.length > 0 && (
        <div className="rounded-md border border-warn/30 bg-surface">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
            <label className="flex cursor-pointer items-center gap-2 font-medium">
              <input
                type="checkbox"
                checked={allMinor}
                onChange={(e) =>
                  toggle(
                    minor.map((r) => r.id),
                    e.target.checked,
                  )
                }
              />
              Acknowledge all {minor.length} routing and address change
              {minor.length === 1 ? "" : "s"}
            </label>
            <button
              type="button"
              className="ml-auto text-[12.5px] text-accent hover:underline"
              onClick={() => setOpen((o) => !o)}
            >
              {open ? "Hide them" : "Show them"}
            </button>
          </div>
          {open && (
            <ul className="max-h-64 list-disc space-y-0.5 overflow-y-auto border-t border-line py-2 pr-3 pl-8 text-[12.5px] text-fg-muted">
              {minor.map((r) => (
                <li key={r.id}>{r.message}</li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  );
}

/**
 * NetworkKeep shows the deployment's network change while it waits for
 * Keep (as on the Network page): a countdown, Keep it and Revert now. With
 * no answer by the deadline the change reverts and the deployment rolls back.
 */
function NetworkKeep({ active }: { active: boolean }) {
  const qc = useQueryClient();
  const net = useQuery({
    queryKey: ["network"],
    queryFn: () => unwrap(api.GET("/network")),
    enabled: active,
    refetchInterval: active ? 1500 : false,
  });
  const tx = net.data?.pending;
  const waiting = active && !!tx && tx.status === "pending";
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!waiting) return;
    // This browser started the change: the Network page treats it as ours.
    markChangeMine(tx!.id);
    const t = setInterval(() => setNow(Date.now()), 500);
    return () => clearInterval(t);
  }, [waiting, tx?.id]); // eslint-disable-line react-hooks/exhaustive-deps
  const done = () => {
    void qc.invalidateQueries({ queryKey: ["network"] });
    void qc.invalidateQueries({ queryKey: ["job"] });
  };
  const keep = useMutation({
    mutationFn: (id: string) =>
      unwrap(
        api.POST("/network/transactions/{id}/confirm", {
          params: { path: { id } },
        }),
      ),
    onSuccess: done,
  });
  const revert = useMutation({
    mutationFn: (id: string) =>
      unwrap(
        api.POST("/network/transactions/{id}/revert", {
          params: { path: { id } },
        }),
      ),
    onSuccess: done,
  });
  if (!waiting) return null;
  const left = (new Date(tx!.deadline).getTime() - now) / 1000;
  const busy = keep.isPending || revert.isPending;
  return (
    <Callout
      tone="warn"
      title={`Keep the new network settings? ${countdown(left)} left`}
    >
      <p>{tx!.summary}</p>
      <p className="mt-1 text-[12.5px] text-fg-muted">
        The deployment waits for your answer. This page still reaching
        EasyOpen5GS means the change works for you: keep it. With no answer
        before the time runs out (for example because the change cut this
        browser off), it is reverted and the deployment rolls back.
      </p>
      <div className="mt-2 flex gap-2">
        <Button
          variant="primary"
          size="sm"
          disabled={busy || left <= 0}
          loading={keep.isPending}
          onClick={() => keep.mutate(tx!.id)}
        >
          Keep it
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={busy}
          loading={revert.isPending}
          onClick={() => revert.mutate(tx!.id)}
        >
          Revert now
        </Button>
      </div>
      <ErrorBox error={keep.error ?? revert.error} className="mt-2" />
    </Callout>
  );
}

/** ShowMore is the footer link that unfolds the rest of a long table. */
function ShowMore({
  open,
  onToggle,
  more,
  less,
  hidden,
}: {
  open: boolean;
  onToggle: () => void;
  more: string;
  less: string;
  hidden?: boolean;
}) {
  if (hidden) return null;
  return (
    <div className="border-t border-line px-4 py-2">
      <button
        type="button"
        className="text-[12.5px] text-accent hover:underline"
        onClick={onToggle}
      >
        {open ? less : more}
      </button>
    </div>
  );
}

/** DeployStep follows the deployment job. */
export function DeployStep({
  jobId,
  onBack,
}: {
  jobId?: number;
  onBack: () => void;
}) {
  const { data: job, error } = useJob(jobId);
  if (error) return <ErrorBox error={error} />;
  if (!job) return <Spinner />;
  const done = !!job.finished_at;
  return (
    <div className="space-y-4">
      <NetworkKeep active={!done} />
      <Card>
        <CardHeader
          title={job.title}
          actions={
            <>
              <JobSummary job={job} />
              <Link
                to="/jobs/$id"
                params={{ id: String(job.id) }}
                className="text-[12.5px] text-accent hover:underline"
              >
                Full log and file diffs
              </Link>
            </>
          }
        />
        <div className="p-3">
          <JobSteps job={job} />
        </div>
        {done && (
          <div className="flex items-center justify-between border-t border-line px-4 py-3 text-[13px]">
            {job.status === "succeeded" ? (
              <span className="text-ok">
                The core is running. Add subscribers, then point your eNodeBs
                and gNodeBs at the RAN-facing addresses.
              </span>
            ) : (
              <span className="text-err">
                {job.error ||
                  "The deployment failed; the previous configuration was restored."}
              </span>
            )}
            <div className="flex gap-2">
              {job.status !== "succeeded" && (
                <Button variant="outline" size="sm" onClick={onBack}>
                  Back to review
                </Button>
              )}
              {job.status === "succeeded" && (
                <Link to="/subscribers">
                  <Button size="sm" variant="secondary">
                    Subscribers
                  </Button>
                </Link>
              )}
              <Link to="/">
                <Button
                  size="sm"
                  variant={job.status === "succeeded" ? "primary" : "secondary"}
                >
                  Overview
                </Button>
              </Link>
            </div>
          </div>
        )}
      </Card>
    </div>
  );
}
