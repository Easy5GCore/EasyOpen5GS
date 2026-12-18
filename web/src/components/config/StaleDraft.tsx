import { Link } from "@tanstack/react-router";
import { useMutation } from "@tanstack/react-query";
import { AlertTriangle, GitMerge, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api, errorMessage, unwrap } from "@/lib/api";
import { draftWarnings, rebaseMessage, type CoreDraftNote } from "@/lib/staledraft";
import { Button, Callout } from "@/components/ui";

/**
 * StaleDraftBanner: the file's draft was made against an older version of
 * the live file (a core deployment or an outside edit changed it since).
 * Applying it as it is would revert that change: rebase it (the draft's
 * edits merged onto the live file) or discard it.
 */
export function StaleDraftBanner({
  component,
  path,
  canWrite,
  onDone,
}: {
  component: string;
  path: string;
  canWrite: boolean;
  onDone: () => void;
}) {
  const rebase = useMutation({
    mutationFn: () =>
      unwrap(api.POST("/config/components/{component}/draft/rebase", { params: { path: { component }, query: { path } } })),
    onSuccess: (r) => {
      const m = rebaseMessage(r);
      if (m.ok) toast.success("Draft rebased", { description: m.text });
      else toast.error("The draft can't be rebased", { description: m.text, duration: 15000 });
      onDone();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  const discard = useMutation({
    mutationFn: () =>
      unwrap(api.DELETE("/config/components/{component}/draft", { params: { path: { component }, query: { path } } })),
    onSuccess: () => {
      toast.success("Draft discarded");
      onDone();
    },
    onError: (e) => toast.error(errorMessage(e)),
  });
  return (
    <div className="flex flex-wrap items-center gap-2 border-b border-warn/30 bg-warn-soft px-4 py-1.5 text-[12.5px] text-warn">
      <AlertTriangle className="size-3.5 shrink-0" />
      <span className="min-w-0 flex-1">
        The live file changed outside this draft and one of its lines clashes with your edit, so the draft was not merged
        automatically. Review &amp; apply lets you choose per line; the live (hand-edited) line is the default. Rebase tries
        the merge again; Discard drops your edits.
      </span>
      {canWrite && (
        <span className="flex shrink-0 items-center gap-1.5">
          <Button size="sm" variant="secondary" loading={rebase.isPending} disabled={discard.isPending} onClick={() => rebase.mutate()}>
            <GitMerge className="size-3.5" /> Rebase
          </Button>
          <Button size="sm" variant="ghost" loading={discard.isPending} disabled={rebase.isPending} onClick={() => discard.mutate()}>
            <Trash2 className="size-3.5" /> Discard
          </Button>
        </span>
      )}
    </div>
  );
}

/** ComponentDraftsCallout: the core review's list of open component drafts. */
export function ComponentDraftsCallout({ drafts }: { drafts?: CoreDraftNote[] | null }) {
  const lines = draftWarnings(drafts);
  if (!lines.length) return null;
  const warn = lines.some((l) => l.tone === "warn");
  return (
    <Callout
      tone={warn ? "warn" : "info"}
      title={`${lines.length} component draft${lines.length === 1 ? "" : "s"} not applied`}
    >
      <ul className="space-y-1">
        {lines.map((l) => (
          <li key={l.component}>
            <Link to="/config/$component" params={{ component: l.component }} className="font-medium text-accent hover:underline">
              {l.title}
            </Link>
            : {l.text}
          </li>
        ))}
      </ul>
    </Callout>
  );
}
