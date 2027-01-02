// The Core setup's "Combined attach as EPS only" switch
// (identity.eps_only_combined_attach), on the identity step while the core
// serves 4G. Texts and terms: lib/combinedattach.ts.
import type { CoreProblem as Problem, CoreSite as Site } from "@/lib/api";
import {
  COMBINED_ATTACH_HINT,
  COMBINED_ATTACH_INTRO,
  COMBINED_ATTACH_LABEL,
  COMBINED_ATTACH_TERMS,
  COMBINED_ATTACH_TITLE,
  combinedAttachStatus,
} from "@/lib/combinedattach";
import { Badge, Callout, Card, CardHeader, Field, Switch } from "@/components/ui";
import { fieldWarning, TermBadge } from "@/components/core/parts";

export function CombinedAttachCard({
  site,
  set,
  problems,
}: {
  site: Site;
  set: (fn: (s: Site) => void) => void;
  problems: Problem[] | null;
}) {
  const on = !!site.identity.eps_only_combined_attach;
  const warn = fieldWarning(problems, "identity.eps_only_combined_attach");
  return (
    <Card>
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            {COMBINED_ATTACH_TITLE}
            {on && <Badge tone="info">on</Badge>}
          </span>
        }
        description={COMBINED_ATTACH_INTRO}
      />
      <div className="space-y-3 p-4">
        <Field label={COMBINED_ATTACH_LABEL} hint={COMBINED_ATTACH_HINT}>
          <div className="flex h-8.5 items-center gap-3">
            <Switch
              checked={on}
              label={COMBINED_ATTACH_LABEL}
              // Off is no key at all, as in plans saved before the setting.
              onCheckedChange={(v) => set((s) => void (s.identity.eps_only_combined_attach = v || undefined))}
            />
            <span className="text-[12.5px] text-fg-muted">{combinedAttachStatus(on)}</span>
          </div>
        </Field>
        {warn && (
          <Callout tone="warn" title="No IMS voice">
            <p className="text-[12.5px]">{warn}</p>
          </Callout>
        )}
        <div className="flex flex-wrap gap-1.5">
          {Object.values(COMBINED_ATTACH_TERMS).map((t) => (
            <TermBadge key={t.label} term={t} />
          ))}
        </div>
      </div>
    </Card>
  );
}
