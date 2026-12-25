// Shared pieces of the EasyIMS link UI: the GET /link query, badges for
// states, impacts and change statuses (each with its explanation), the
// copy button, the check list and the plan summary used by the approval
// and unlink reviews.
import { lazy, Suspense, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  Check,
  CheckCircle2,
  CircleDashed,
  ClipboardCopy,
  TriangleAlert,
  XCircle,
} from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import {
  changeStatusInfo,
  fieldDiff,
  impactInfo,
  peerStateInfo,
  type LinkCheck,
  type PeerKind,
} from "@/lib/link";
import { cn } from "@/lib/utils";
import { Badge, Button, Dialog, Spinner, Tip } from "@/components/ui";
import { unitName } from "@/components/core/CoreDeploy";

const DiffViewer = lazy(() =>
  import("@/components/monaco/editors").then((m) => ({
    default: m.DiffViewer,
  })),
);

/** The editor language of a rendered file, for its diff. */
export function diffLanguage(path: string): string {
  if (/\.ya?ml$/.test(path)) return "yaml";
  if (/\.json$/.test(path)) return "json";
  if (/\.(sh|bash)$/.test(path)) return "shell";
  return "plaintext";
}

/** useLink is GET /link, shared by the panel, the badge and the dialogs. */
export function useLink(kind: PeerKind = "easyims") {
  return useQuery({
    queryKey: ["link", kind],
    queryFn: () => unwrap(api.GET("/link", { params: { query: { kind } } })),
    refetchInterval: 10_000,
    retry: false,
  });
}

export function StateBadge({
  state,
  kind,
}: {
  state?: string;
  kind?: PeerKind;
}) {
  const s = peerStateInfo(kind, state);
  return (
    <Tip content={s.explain}>
      <Badge tone={s.tone}>{s.word}</Badge>
    </Tip>
  );
}

export function ImpactBadge({ impact }: { impact?: string }) {
  const i = impactInfo(impact);
  return (
    <Tip
      content={
        <span>
          <b>Impact: {i.word}.</b> {i.explain}
        </span>
      }
    >
      <Badge tone={i.tone}>{i.word}</Badge>
    </Tip>
  );
}

export function ChangeStatusBadge({ status }: { status?: string }) {
  const s = changeStatusInfo(status);
  return (
    <Tip content={s.explain}>
      <Badge tone={s.tone}>{s.word}</Badge>
    </Tip>
  );
}

/** CopyButton copies text and says so. */
export function CopyButton({
  text,
  label = "Copy",
  what = "Copied",
}: {
  text: string;
  label?: string;
  what?: string;
}) {
  const [done, setDone] = useState(false);
  return (
    <Button
      size="sm"
      variant="outline"
      onClick={() =>
        void navigator.clipboard?.writeText(text).then(
          () => {
            setDone(true);
            toast.success(what);
            setTimeout(() => setDone(false), 1500);
          },
          () =>
            toast.error(
              "The browser refused the clipboard: select the text and copy it by hand",
            ),
        )
      }
    >
      {done ? (
        <Check className="size-3.5" />
      ) : (
        <ClipboardCopy className="size-3.5" />
      )}{" "}
      {label}
    </Button>
  );
}

const resultIcon: Record<LinkCheck["result"], React.ReactNode> = {
  pass: <CheckCircle2 className="size-4 text-ok" />,
  warn: <TriangleAlert className="size-4 text-warn" />,
  fail: <XCircle className="size-4 text-err" />,
  skip: <CircleDashed className="size-4 text-fg-subtle" />,
};

const resultWord: Record<LinkCheck["result"], string> = {
  pass: "Passes",
  warn: "Needs attention",
  fail: "Fails",
  skip: "Not checked (it doesn't apply to this setup)",
};

/** CheckRows lists link checks, the side responsible on each. */
export function CheckRows({ checks }: { checks: LinkCheck[] }) {
  return (
    <ul className="divide-y divide-line">
      {checks.map((c) => (
        <li key={c.side + c.id} className="flex items-start gap-2.5 px-4 py-2">
          <Tip content={resultWord[c.result]}>
            <span className="mt-0.5 shrink-0">{resultIcon[c.result]}</span>
          </Tip>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[13px] font-medium">{c.title}</span>
              <span className="mono text-[11.5px] text-fg-subtle">{c.id}</span>
              <Tip
                content={
                  c.side === "core"
                    ? "Checked by this core (EasyOpen5GS) on its own side of the link"
                    : "Checked by EasyIMS on its side and reported in its last heartbeat"
                }
              >
                <Badge tone={c.side === "core" ? "neutral" : "info"}>
                  {c.side === "core" ? "this core" : "EasyIMS"}
                </Badge>
              </Tip>
            </div>
            {c.detail && (
              <p className="text-[12.5px] text-fg-muted">{c.detail}</p>
            )}
            {c.fix && c.result !== "pass" && (
              <p className="text-[12.5px] text-warn">Fix: {c.fix}</p>
            )}
          </div>
        </li>
      ))}
    </ul>
  );
}

/** PlanSummary is a link plan in words: the field changes (before → after),
 * the services and their impact, the files, and the network summary. */
export function PlanSummary({
  plan,
  diffs,
}: {
  plan: Schemas["LinkPlan"];
  diffs?: Schemas["LinkPlanFile"][];
}) {
  const files = plan.files ?? [];
  const changedFiles = files.filter((f) => f.status !== "unchanged");
  const [open, setOpen] = useState<Schemas["LinkPlanFile"] | null>(null);
  const diffOf = (path: string) =>
    diffs?.find(
      (d) =>
        d.path === path &&
        (d.original !== undefined || d.modified !== undefined),
    );
  return (
    <div className="space-y-4">
      <section>
        <h4 className="label-caps mb-1.5">
          What changes ({plan.changes?.length ?? 0})
        </h4>
        {plan.changes?.length ? (
          <ul className="divide-y divide-line rounded-md border border-line">
            {plan.changes.map((c, i) => (
              <li key={i} className="px-3 py-2 text-[13px]">
                <div className="flex flex-wrap items-baseline gap-2">
                  <span className="mono text-[12px] text-fg-muted">
                    {c.path}
                  </span>
                  {c.text && <span>{c.text}</span>}
                </div>
                {fieldDiff(c.before, c.after).map((d) => (
                  <div
                    key={d.key}
                    className="mono mt-0.5 flex flex-wrap items-center gap-1.5 text-[12px] break-all"
                  >
                    {d.key && <span className="text-fg-muted">{d.key}</span>}
                    <span className="rounded bg-err-soft px-1.5 text-err line-through decoration-err/40">
                      {d.before}
                    </span>
                    <span className="text-fg-subtle">→</span>
                    <span className="rounded bg-ok-soft px-1.5 text-ok">
                      {d.after}
                    </span>
                  </div>
                ))}
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-[13px] text-fg-muted">
            No setting changes: the plan only re-renders files.
          </p>
        )}
      </section>
      <section>
        <h4 className="label-caps mb-1.5">Services</h4>
        {plan.units?.filter((u) => u.action !== "none").length ? (
          <ul className="space-y-1">
            {plan.units
              .filter((u) => u.action !== "none")
              .map((u) => (
                <li
                  key={u.unit}
                  className="flex flex-wrap items-center gap-2 text-[13px]"
                >
                  <ImpactBadge impact={u.impact} />
                  <span className="font-medium">{unitName(u.unit)}</span>
                  <span className="mono text-[12px] text-fg-subtle">
                    {u.unit}
                  </span>
                  <Badge tone="neutral">{u.action}</Badge>
                  {u.reason && (
                    <span className="basis-full pl-1 text-[12px] text-fg-muted">
                      {u.reason}
                    </span>
                  )}
                </li>
              ))}
          </ul>
        ) : (
          <p className="text-[13px] text-fg-muted">
            Nothing restarts or reloads.
          </p>
        )}
      </section>
      <section>
        <h4 className="label-caps mb-1.5">
          Files ({changedFiles.length} changed of {files.length})
        </h4>
        <ul className="flex flex-wrap gap-1.5">
          {changedFiles.map((f) => {
            const d = diffOf(f.path);
            const what =
              f.status === "new"
                ? "A new file"
                : f.status === "delete"
                  ? "The file is removed"
                  : "The file's content changes";
            const cls = cn(
              "mono rounded border border-line px-1.5 py-0.5 text-[12px]",
              f.status === "new" && "text-ok",
              f.status === "delete" && "text-err",
              d && "cursor-pointer hover:border-accent hover:text-accent",
            );
            return (
              <li key={f.path}>
                <Tip
                  content={d ? `${what}: open the diff (secrets masked)` : what}
                >
                  {d ? (
                    <button
                      type="button"
                      className={cls}
                      onClick={() => setOpen(d)}
                    >
                      {f.path}
                    </button>
                  ) : (
                    <span className={cls}>{f.path}</span>
                  )}
                </Tip>
              </li>
            );
          })}
          {changedFiles.length === 0 && (
            <li className="text-[13px] text-fg-muted">No file changes.</li>
          )}
        </ul>
      </section>
      {(plan.network?.summary?.length ?? 0) > 0 && (
        <section>
          <h4 className="label-caps mb-1.5">Network</h4>
          <ul className="list-disc space-y-0.5 pl-5 text-[13px]">
            {plan.network.summary.map((s, i) => (
              <li key={i}>{s}</li>
            ))}
          </ul>
        </section>
      )}
      <Dialog
        open={!!open}
        onOpenChange={(v) => !v && setOpen(null)}
        title={open?.path}
        description="The file in force (left) and as this change writes it (right); secrets masked."
        full
      >
        {open && (
          <div className="h-[70vh]">
            <Suspense fallback={<Spinner />}>
              <DiffViewer
                original={open.original ?? ""}
                modified={open.modified ?? ""}
                language={diffLanguage(open.path)}
                path={open.path}
              />
            </Suspense>
          </div>
        )}
      </Dialog>
      {(plan.warnings?.length ?? 0) > 0 && (
        <section>
          <h4 className="label-caps mb-1.5">Not applied in this version</h4>
          <ul className="list-disc space-y-0.5 pl-5 text-[13px] text-fg-muted">
            {plan.warnings.map((w, i) => (
              <li key={i}>
                {w.message}{" "}
                <span className="mono text-[11.5px]">({w.code})</span>
              </li>
            ))}
          </ul>
        </section>
      )}
    </div>
  );
}
