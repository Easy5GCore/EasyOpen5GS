// The Additional PLMNs editor of the Core setup's identity step, and the
// PLMN card of the review. Helpers and every explanation: lib/plmn.ts.
import { Plus, Trash2 } from "lucide-react";
import type { CoreProblem as Problem, CoreSite as Site } from "@/lib/api";
import { problemsAt } from "@/lib/core";
import {
  dnnChoices,
  EDITOR_INTRO,
  gutiNote,
  imsAvailable,
  imsNote,
  maxExtraPLMNs,
  newExtraPLMN,
  noneText,
  NOT_COVERED,
  PLMN_TERMS,
  plmnID,
  REVIEW_INTRO,
  servedPLMNs,
  setExtraIMS,
  SUBSCRIBERS_NOTE,
  tacLabel,
} from "@/lib/plmn";
import { Badge, Button, Callout, Card, CardHeader, ErrorBox, Field, Input, Switch, Tip } from "@/components/ui";
import { fieldError, Help, ListInput, TermBadge } from "@/components/core/parts";

const term = (k: keyof typeof PLMN_TERMS) => PLMN_TERMS[k];

export function ExtraPLMNsCard({
  site,
  set,
  problems,
}: {
  site: Site;
  set: (fn: (s: Site) => void) => void;
  problems: Problem[] | null;
}) {
  const id = site.identity;
  const extras = id.extra_plmns ?? [];
  const max = maxExtraPLMNs(site.core_type);
  const { data, ims } = dnnChoices(site);
  const imsOK = imsAvailable(site);
  const primaryTACs = (id.tacs ?? []).join(", ");
  const err = (f: string) => fieldError(problems, f);
  // Errors below one field (identity.extra_plmns[0].dnns[1] under .dnns).
  const errUnder = (f: string) => problemsAt(problems, f).find((p) => p.severity === "error")?.message;
  const edit = (i: number, fn: (x: NonNullable<Site["identity"]["extra_plmns"]>[number]) => void) =>
    set((s) => {
      const x = s.identity.extra_plmns?.[i];
      if (x) fn(x);
    });
  return (
    <Card>
      <CardHeader
        title={
          <span className="inline-flex items-center gap-2">
            Additional PLMNs <Help>{term("additional").help}</Help>
          </span>
        }
        description={EDITOR_INTRO}
        actions={
          <Button
            size="sm"
            variant="outline"
            disabled={extras.length >= max}
            onClick={() => set((s) => void (s.identity.extra_plmns = [...(s.identity.extra_plmns ?? []), newExtraPLMN(s)]))}
          >
            <Plus className="size-3.5" /> Add PLMN
          </Button>
        }
      />
      <div className="space-y-3 p-4">
        <ErrorBox error={err("identity.extra_plmns")} />
        {extras.length === 0 && <p className="text-[12.5px] text-fg-muted">{noneText(site)}</p>}
        {extras.map((x, i) => {
          const f = `identity.extra_plmns[${i}]`;
          const picked = new Set((x.dnns ?? []).map((n) => n.toLowerCase()));
          const known = [...data, ...ims].map((d) => d.toLowerCase());
          const missing = (x.dnns ?? []).filter((n) => !known.includes(n.toLowerCase()));
          return (
            <div key={i} className="rounded-md border border-line p-3">
              <div className="mb-3 flex items-center justify-between gap-2">
                <Tip content={term("additional").help}>
                  <span className="cursor-help text-[13px] font-medium">
                    Additional PLMN: <span className="mono">{plmnID(x.mcc, x.mnc)}</span>
                  </span>
                </Tip>
                <Button size="icon" variant="ghost" aria-label={`Remove PLMN ${plmnID(x.mcc, x.mnc)}`} onClick={() => set((s) => void s.identity.extra_plmns?.splice(i, 1))}>
                  <Trash2 className="size-4" />
                </Button>
              </div>
              <ErrorBox error={err(f)} className="mb-2" />
              <div className="grid gap-4 sm:grid-cols-3">
                <Field label="MCC" hint={term("mcc").help} error={err(`${f}.mcc`)}>
                  <Input
                    className="mono"
                    value={x.mcc}
                    maxLength={3}
                    inputMode="numeric"
                    placeholder="315"
                    aria-invalid={!!err(`${f}.mcc`) || undefined}
                    onChange={(e) => edit(i, (y) => void (y.mcc = e.target.value.replace(/\D/g, "")))}
                  />
                </Field>
                <Field label="MNC" hint={term("mnc").help} error={err(`${f}.mnc`)}>
                  <Input
                    className="mono"
                    value={x.mnc}
                    maxLength={3}
                    inputMode="numeric"
                    placeholder="010"
                    aria-invalid={!!err(`${f}.mnc`) || undefined}
                    onChange={(e) => edit(i, (y) => void (y.mnc = e.target.value.replace(/\D/g, "")))}
                  />
                </Field>
                <Field label="Tracking area codes (TAC)" hint={term("tac").help} error={errUnder(`${f}.tacs`)}>
                  <ListInput
                    value={(x.tacs ?? []).map(String)}
                    placeholder={primaryTACs ? `Same as the primary: ${primaryTACs}` : "Same as the primary"}
                    invalid={!!errUnder(`${f}.tacs`)}
                    onChange={(v) => edit(i, (y) => void (y.tacs = v.map((t) => parseInt(t, 10)).filter((n) => !Number.isNaN(n))))}
                  />
                </Field>
              </div>
              <div className="mt-3 grid gap-4 sm:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
                <div>
                  <p className="mb-1.5 flex items-center gap-1.5 text-xs font-medium text-fg-muted">
                    APNs / DNNs <Help>{term("dnn").help}</Help>
                  </p>
                  <div className="flex flex-wrap gap-x-4 gap-y-2">
                    {data.map((n) => (
                      <label key={n} className="inline-flex items-center gap-1.5 text-[13px]">
                        <Switch
                          checked={picked.has(n.toLowerCase())}
                          label={`Offer ${n} on PLMN ${plmnID(x.mcc, x.mnc)}`}
                          onCheckedChange={(on) =>
                            edit(i, (y) => {
                              const rest = (y.dnns ?? []).filter((d) => d.toLowerCase() !== n.toLowerCase());
                              y.dnns = on ? [...rest, n] : rest;
                            })
                          }
                        />
                        <span className="mono">{n}</span>
                      </label>
                    ))}
                    {ims.map((n) => (
                      <Tip key={n} content={`${n}: ${term(n.toLowerCase() === "xcap" ? "xcap" : "ims").help}`}>
                        <label className={`inline-flex cursor-help items-center gap-1.5 text-[13px] ${x.ims ? "" : "text-fg-subtle"}`}>
                          <Switch
                            checked={picked.has(n.toLowerCase())}
                            disabled={!x.ims && !picked.has(n.toLowerCase())}
                            label={x.ims ? `Offer ${n} on PLMN ${plmnID(x.mcc, x.mnc)}` : `${n} needs IMS on for PLMN ${plmnID(x.mcc, x.mnc)}`}
                            onCheckedChange={(on) =>
                              edit(i, (y) => {
                                const rest = (y.dnns ?? []).filter((d) => d.toLowerCase() !== n.toLowerCase());
                                y.dnns = on && y.ims ? [...rest, n] : rest;
                              })
                            }
                          />
                          <span className="mono">{n}</span>
                        </label>
                      </Tip>
                    ))}
                    {missing.map((n) => (
                      <Badge key={n} tone="err">
                        Unknown: {n}
                      </Badge>
                    ))}
                  </div>
                  {errUnder(`${f}.dnns`) && <p className="mt-1 text-xs text-err">{errUnder(`${f}.dnns`)}</p>}
                </div>
                <div>
                  <p className="mb-1.5 flex items-center gap-1.5 text-xs font-medium text-fg-muted">
                    IMS <Help>{term("ims").help}</Help>
                  </p>
                  <label className="inline-flex items-center gap-1.5 text-[13px]">
                    <Switch
                      checked={!!x.ims}
                      disabled={!imsOK && !x.ims}
                      label={`IMS on PLMN ${plmnID(x.mcc, x.mnc)}`}
                      onCheckedChange={(on) =>
                        set((s) => {
                          const y = s.identity.extra_plmns?.[i];
                          if (y) setExtraIMS(s, y, on);
                        })
                      }
                    />
                    <span className={x.ims ? "text-ok" : undefined}>IMS: {x.ims ? "On" : "Off"}</span>
                  </label>
                  <p className="mt-1 text-xs text-fg-subtle">{imsNote(site, x)}</p>
                  {err(`${f}.ims`) && <p className="mt-1 text-xs text-err">{err(`${f}.ims`)}</p>}
                </div>
              </div>
            </div>
          );
        })}
        {extras.length > 0 && (
          <>
            <Callout tone="warn" title="What phones get (GUTI)">
              <p className="mb-1 text-[12.5px] text-fg-muted">{term("guti").help}</p>
              <ul className="list-disc space-y-1 pl-4 text-[12.5px]">
                {gutiNote(site).map((t) => (
                  <li key={t}>{t}</li>
                ))}
              </ul>
            </Callout>
            <Callout tone="info" title="Subscribers and radios">
              <p className="text-[12.5px]">{SUBSCRIBERS_NOTE}</p>
            </Callout>
          </>
        )}
        <p className="text-[12px] text-fg-subtle">{NOT_COVERED}</p>
      </div>
    </Card>
  );
}

/** The review's PLMN card: shown when the plan serves additional PLMNs. */
export function PLMNReviewCard({ site }: { site?: Site }) {
  if (!site || !(site.identity.extra_plmns ?? []).length) return null;
  const served = servedPLMNs(site);
  const extras = site.identity.extra_plmns ?? [];
  return (
    <Card>
      <CardHeader
        title="PLMNs"
        description={REVIEW_INTRO}
      />
      <ul className="divide-y divide-line text-[13px]">
        {served.map((p, i) => {
          const x = i > 0 ? extras[i - 1] : undefined;
          return (
            <li key={i} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2">
              <TermBadge term={p.primary ? term("primary") : term("additional")} tone={p.primary ? "accent" : "info"} />
              <span>
                PLMN: <span className="mono">{plmnID(p.mcc, p.mnc)}</span>
              </span>
              <span className="mono text-fg-muted">{tacLabel(p)}</span>
              <span className="text-fg-muted">
                APNs: <span className="mono">{p.primary ? (site.dnns ?? []).map((d) => d.name).join(", ") : (x?.dnns ?? []).join(", ") || "—"}</span>
              </span>
              <span className={site.ims?.enabled && (p.primary || x?.ims) ? "text-ok" : "text-fg-muted"}>
                IMS: {site.ims?.enabled && (p.primary || x?.ims) ? "On" : "Off"}
              </span>
            </li>
          );
        })}
      </ul>
      <p className="border-t border-line px-4 py-2 text-[12px] text-fg-subtle">{NOT_COVERED}</p>
    </Card>
  );
}
