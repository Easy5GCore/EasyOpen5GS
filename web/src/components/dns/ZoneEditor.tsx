// The zone editor (the Records tab): the operator's records, the core
// plan's dns.records, as a table or as zone-file text (Advanced), edited in
// the core draft like every other part of the plan: Save draft, then Review
// & deploy (the same review and deployment as Core setup), History at the
// page's top right. A deployment publishes them to EasyDNS (GET /link/dns)
// and, in DNS mode local, to this core's BIND. Generated records are listed
// below, read-only; an A record with Override answers one of their names.
import { lazy, Suspense, useState } from "react";
import { toast } from "sonner";
import { Code2, Pencil, Play, Plus, Save, Table2, Trash2, Undo2 } from "lucide-react";
import type { CoreProblem } from "@/lib/api";
import {
  parseZoneText,
  recordProblems,
  recordTypes,
  toZoneText,
  typeOf,
  typeOrder,
  usesAddress,
  valueOf,
  withValue,
  type OpRecord,
} from "@/lib/zoneedit";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Confirm,
  Dialog,
  Dot,
  Empty,
  ErrorBox,
  Field,
  Input,
  PageActionBar,
  Segmented,
  Select,
  Spinner,
  Switch,
  Table,
  Td,
  Th,
  Tip,
} from "@/components/ui";
import { DeployStep, ReviewStep } from "@/components/core/CoreDeploy";
import { useCoreDraft } from "@/components/core/useCoreDraft";

const CodeEditor = lazy(() => import("@/components/monaco/editors").then((m) => ({ default: m.CodeEditor })));

type View = "table" | "advanced";
type Step = "edit" | "review" | "deploy";

function RecordDialog({
  open,
  initial,
  onClose,
  onSave,
}: {
  open: boolean;
  initial: OpRecord;
  onClose: () => void;
  onSave: (r: OpRecord) => void;
}) {
  const [r, setR] = useState<OpRecord>(initial);
  const t = typeOf(r);
  const info = recordTypes[t];
  return (
    <Dialog
      open={open}
      onOpenChange={(v) => !v && onClose()}
      title={initial.name ? "Edit Record" : "Add Record"}
      description="A record of the core plan (dns.records): checked when you save the draft, live after Review & deploy."
      footer={
        <>
          <Button variant="ghost" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" size="sm" disabled={!r.name.trim() || !valueOf(r).trim()} onClick={() => onSave(withValue(r, valueOf(r)))}>
            Done
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <Field label="Name" hint="Absolute, without the trailing dot: wo.example.net, _sip._udp.example.net">
          <Input
            className="mono"
            value={r.name}
            placeholder="wo.example.net"
            onChange={(e) => setR({ ...r, name: e.target.value.trim().toLowerCase().replace(/\.$/, "") })}
          />
        </Field>
        <div className="grid grid-cols-[8rem_1fr] gap-3">
          <Field label="Type">
            <Select
              value={t}
              onChange={(e) => setR(withValue({ ...r, type: e.target.value, override: e.target.value === "A" && r.override }, ""))}
            >
              {typeOrder.map((x) => (
                <option key={x} value={x}>
                  {x}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="TTL" hint="Seconds; empty: the zone's">
            <Input
              className="mono"
              inputMode="numeric"
              value={r.ttl ? String(r.ttl) : ""}
              placeholder="300"
              onChange={(e) => setR({ ...r, ttl: Number(e.target.value.replace(/\D/g, "")) || undefined })}
            />
          </Field>
        </div>
        <Field label={usesAddress(t) ? "Address" : "Value"} hint={`${info.explain} Example: ${info.example}`}>
          <Input className="mono" value={valueOf(r)} placeholder={info.example} onChange={(e) => setR(withValue(r, e.target.value))} />
        </Field>
        {t === "A" && (
          <label className="flex items-start gap-2 text-sm">
            <Switch checked={!!r.override} onCheckedChange={(v) => setR({ ...r, override: v })} label="Override" />
            <span>
              <span className="font-medium">Override:</span>{" "}
              <span className="text-fg-muted">
                the name is one of the core's own (amf, nrf...): this address answers it instead. Every NF and phone that reaches it by name
                follows; the NF still listens on its own address.
              </span>
            </span>
          </label>
        )}
      </div>
    </Dialog>
  );
}

function ProblemText({ problems }: { problems: CoreProblem[] }) {
  if (problems.length === 0) return null;
  return (
    <div className="mt-0.5 space-y-0.5">
      {problems.map((p, i) => (
        <p key={i} className={`text-xs break-words ${p.severity === "error" ? "text-err" : "text-warn"}`}>
          {p.message}
        </p>
      ))}
    </div>
  );
}

/** ZoneEditor is the operator records' card with its bottom bar. */
export function ZoneEditor({ onStep }: { onStep?: (s: Step) => void }) {
  const c = useCoreDraft();
  const [view, setView] = useState<View>("table");
  const [step, setStepState] = useState<Step>("edit");
  const [editing, setEditing] = useState<{ index: number; rec: OpRecord } | null>(null);
  const [text, setText] = useState<string>();
  const [toReview, setToReview] = useState(false);
  const setStep = (s: Step) => {
    setStepState(s);
    onStep?.(s);
  };

  if (!c.work || !c.st.data) {
    return (
      <Card>
        <ErrorBox error={c.st.error} className="m-4" />
        {!c.st.error && <Spinner />}
      </Card>
    );
  }
  const state = c.st.data;
  const records: OpRecord[] = (c.work.dns?.records ?? []) as OpRecord[];
  const problems = (state.problems ?? []).filter((p) => p.field.startsWith("dns.records"));
  const parsed = text === undefined ? null : parseZoneText(text);
  const setRecords = (rs: OpRecord[]) =>
    c.set((s) => {
      s.dns = { clients: [], records: [], ...s.dns };
      s.dns.records = rs as typeof s.dns.records;
    });
  const review = async () => {
    if (parsed && parsed.errors.length) return;
    setToReview(true);
    const ok = await c.saveNow();
    setToReview(false);
    if (ok) setStep("review");
  };

  if (step === "review" || step === "deploy") {
    return (
      <div className="space-y-4">
        {step === "review" ? (
          <ReviewStep
            canDeploy={c.writable && c.missing.length === 0}
            deploying={c.deploy.isPending}
            onDeploy={(ack, overwrite) => c.deploy.mutate({ ack, overwrite }, { onSuccess: () => setStep("deploy") })}
            error={c.deploy.error}
            goStep={() => setStep("edit")}
            deployed={state.deployed}
          />
        ) : (
          <DeployStep jobId={c.jobId} onBack={() => void review()} />
        )}
        <PageActionBar>
          <Button variant="outline" size="sm" onClick={() => setStep("edit")}>
            <Pencil className="size-3.5" /> Back To The Records
          </Button>
        </PageActionBar>
      </div>
    );
  }

  return (
    <>
      <Card>
        <CardHeader
          title="Your Records"
          description="Records of your own in the core plan (dns.records): A, AAAA, CNAME, SRV, NAPTR, TXT, MX and PTR. A name inside one of the core's zones joins it, any other gets a zone of its own. An A record with Override answers one of the core's own names instead of the generated one. Saved to the draft; live, on EasyDNS and on this core, after Review & deploy."
          actions={
            <Segmented<View>
              value={view}
              onChange={(v) => {
                if (v === view) return;
                if (v === "advanced") setText(toZoneText(records));
                else if (parsed?.errors.length) return; // fix the lines first
                else setText(undefined);
                setView(v);
              }}
              options={[
                { value: "table", label: <span className="inline-flex items-center gap-1.5"><Table2 className="size-3.5" />Table</span> },
                { value: "advanced", label: <span className="inline-flex items-center gap-1.5"><Code2 className="size-3.5" />Advanced</span> },
              ]}
            />
          }
        />
        {view === "advanced" ? (
          <div className="border-t border-line">
            <div className="h-[22rem]">
              <Suspense fallback={<Spinner />}>
                <CodeEditor
                  value={text ?? ""}
                  language="plaintext"
                  path="dns.records.zone"
                  readOnly={!c.writable}
                  toolbar={false}
                  onChange={(v) => {
                    setText(v);
                    const p = parseZoneText(v);
                    if (p.errors.length === 0) setRecords(p.records);
                  }}
                />
              </Suspense>
            </div>
            {parsed && parsed.errors.length > 0 && (
              <Callout tone="warn" title="Not Taken Yet" className="m-3">
                {parsed.errors.map((e) => (
                  <div key={e.line} className="text-sm">
                    Line {e.line}: {e.message}
                  </div>
                ))}
              </Callout>
            )}
          </div>
        ) : records.length === 0 ? (
          <Empty title="No Records Of Your Own">The core publishes its generated records only. Add one for a name of your own.</Empty>
        ) : (
          <Table className="table-fixed">
            <colgroup>
              <col className="w-[36%]" />
              <col className="w-[6.5rem]" />
              <col className="w-[4.5rem]" />
              <col />
              <col className="w-[5.5rem]" />
            </colgroup>
            <thead>
              <tr>
                <Th>Name</Th>
                <Th>Type</Th>
                <Th>TTL</Th>
                <Th>Value</Th>
                <Th />
              </tr>
            </thead>
            <tbody>
              {records.map((r, i) => {
                const ps = recordProblems(problems, i);
                return (
                  <tr key={i}>
                    <Td className="text-xs">
                      <span className="font-mono break-all">{r.name}</span>
                      <ProblemText problems={ps} />
                    </Td>
                    <Td>
                      <Tip content={recordTypes[typeOf(r)]?.explain}>
                        <span className="inline-flex flex-col items-start gap-1">
                          <Badge>{typeOf(r)}</Badge>
                          {r.override && <Badge tone="warn">Override</Badge>}
                        </span>
                      </Tip>
                    </Td>
                    <Td className="tabular-nums">{r.ttl || "Zone"}</Td>
                    <Td className="font-mono text-xs break-all">{valueOf(r)}</Td>
                    <Td className="text-right">
                      {c.writable && (
                        <span className="inline-flex">
                          <Button size="icon" variant="ghost" aria-label="Edit record" onClick={() => setEditing({ index: i, rec: r })}>
                            <Pencil className="size-3.5" />
                          </Button>
                          <Button size="icon" variant="ghost" aria-label="Remove record" onClick={() => setRecords(records.filter((_, k) => k !== i))}>
                            <Trash2 className="size-3.5" />
                          </Button>
                        </span>
                      )}
                    </Td>
                  </tr>
                );
              })}
            </tbody>
          </Table>
        )}
        {view === "table" && c.writable && (
          <div className="border-t border-line px-4 py-2.5">
            <Button size="sm" variant="outline" onClick={() => setEditing({ index: -1, rec: { name: "", address: "" } })}>
              <Plus className="size-3.5" /> Add Record
            </Button>
          </div>
        )}
      </Card>
      {editing && (
        <RecordDialog
          open
          initial={editing.rec}
          onClose={() => setEditing(null)}
          onSave={(r) => {
            setRecords(editing.index < 0 ? [...records, r] : records.map((x, k) => (k === editing.index ? r : x)));
            setEditing(null);
          }}
        />
      )}
      <ErrorBox error={c.save.error} />
      <PageActionBar>
        {!c.writable && <Badge>Read Only</Badge>}
        {c.dirty && (
          <Badge tone="warn">
            <Dot tone="warn" /> Unsaved Changes
          </Badge>
        )}
        {c.writable && c.dirty && (
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              c.discard();
              setText(undefined);
              setView("table");
            }}
            disabled={c.save.isPending}
          >
            <Undo2 className="size-3.5" /> Discard
          </Button>
        )}
        {c.writable && (
          <Button
            variant="outline"
            size="sm"
            disabled={!c.unsaved || !!parsed?.errors.length}
            loading={c.save.isPending && !toReview}
            onClick={() => c.save.mutate(c.work!, { onSuccess: () => toast.success("Draft saved. Review & deploy to publish it.") })}
          >
            <Save className="size-3.5" /> Save
          </Button>
        )}
        {c.writable && (
          <Button variant="primary" size="sm" disabled={c.deploy.isPending || !!parsed?.errors.length} loading={toReview} onClick={() => void review()}>
            <Play className="size-3.5" /> Review & deploy
          </Button>
        )}
      </PageActionBar>
      <Confirm
        open={c.blocker.status === "blocked"}
        onOpenChange={(v) => !v && c.blocker.reset?.()}
        title="Leave without saving?"
        confirmLabel="Discard changes"
        danger
        onConfirm={() => c.blocker.proceed?.()}
      >
        Your record changes are not saved and will be lost.
      </Confirm>
    </>
  );
}
