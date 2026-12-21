// The Chrony page's "Settings" view: every chrony.conf directive of the
// installed chrony as a form, grouped as in chrony.conf(5), each with the
// manual's text for every field. Every line of the configuration is listed
// in chronyd's reading order, with which one counts. Changes go to the
// chrony component's shared draft (POST /chrony/config/changes): a change
// edits a line where it is (hand-edited files keep their shape), new lines
// go to EasyOpen5GS's own files, removing a line of another file comments
// it out. "Review & apply" (the page's bottom bar) shows the diff, chronyd
// checks the staged files, then they are applied.
import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { BookOpen, ExternalLink, EyeOff, KeyRound, Pencil, Plus, RotateCcw, Search, ShieldCheck, Trash2, Upload } from "lucide-react";
import { api, errorMessage, unwrap } from "@/lib/api";
import { cn } from "@/lib/utils";
import {
  REPEAT_TEXT,
  activeCount,
  argHint,
  byGroup,
  emptyLine,
  entriesOf,
  entryState,
  fieldErrors,
  formLabel,
  manualDoc,
  normalized,
  renderLine,
  setOpt,
  shortPath,
  type ArgSpec,
  type ChronyConfig,
  type ChronyLine,
  type ConfEntry,
  type DirectiveDoc,
  type LineChange,
  type ManualOption,
} from "@/lib/chrony";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Confirm,
  Dialog,
  ErrorBox,
  Field,
  Input,
  Segmented,
  Select,
  Spinner,
  Switch,
  Textarea,
  Tip,
} from "@/components/ui";
import { StaleDraftBanner } from "@/components/config/StaleDraft";

/** Doc shows a manual text: the first paragraph, the rest on demand. */
function Doc({ text, className }: { text?: string | null; className?: string }) {
  const [open, setOpen] = useState(false);
  if (!text) return null;
  const paras = text.split(/\n\n+/);
  const shown = open ? paras : paras.slice(0, 1);
  return (
    <div className={cn("space-y-1.5 text-[12.5px] leading-relaxed text-fg-muted", className)}>
      {shown.map((p, i) => (
        <p key={i} className={cn("whitespace-pre-wrap", p.startsWith("Example:") && "mono rounded bg-surface-2 px-2 py-1 text-[11.5px]")}>
          {p}
        </p>
      ))}
      {paras.length > 1 && (
        <button type="button" className="text-[12px] text-accent hover:underline" onClick={() => setOpen(!open)}>
          {open ? "Less" : "More from the manual"}
        </button>
      )}
    </div>
  );
}

function OptDoc({ doc }: { doc?: ManualOption }) {
  if (!doc?.description) return null;
  return (
    <>
      <Doc text={doc.description} />
      {doc.default_text && <p className="text-[11.5px] text-fg-subtle">Default: {doc.default_text}</p>}
    </>
  );
}

/* ---------- One value ---------- */

function ArgInput({ a, value, onChange, error, label }: { a: ArgSpec; value: string; onChange: (v: string) => void; error?: string; label: string }) {
  const cls = cn("mono h-8", error && "border-err");
  if (a.type === "keyword") {
    return (
      <label className="flex items-center gap-2 text-[13px]">
        <Switch checked={value === a.literal} onCheckedChange={(v) => onChange(v ? (a.literal ?? "") : "")} label={label} />
        <span className="mono">{a.literal}</span>
      </label>
    );
  }
  if (a.type === "enum" && a.values?.length) {
    return (
      <Select className={cls} value={value} aria-label={label} onChange={(e) => onChange(e.target.value)}>
        {(a.optional || !value) && <option value="">{a.optional ? "(not set)" : "Choose…"}</option>}
        {a.values.map((v) => (
          <option key={v} value={v}>
            {v}
            {a.value_labels?.[v] ? ` · ${a.value_labels[v]}` : ""}
          </option>
        ))}
      </Select>
    );
  }
  return (
    <Input
      className={cls}
      value={value}
      aria-label={label}
      aria-invalid={!!error || undefined}
      placeholder={a.placeholder || (a.paths?.length === 1 && !a.paths[0].includes("*") ? a.paths[0] : a.name)}
      inputMode={a.type === "int" || a.type === "port" || a.type === "float" ? "decimal" : undefined}
      onChange={(e) => onChange(e.target.value)}
    />
  );
}

/* ---------- The line editor ---------- */

type Target = { entry?: ConfEntry; directive: DirectiveDoc };

function LineEditor({
  target,
  spec,
  onClose,
  onSaved,
}: {
  target: Target;
  spec: { own_sources: string; own_conf: string };
  onClose: () => void;
  onSaved: (cfg: ChronyConfig) => void;
}) {
  const d = target.directive;
  const e = target.entry;
  const [line, setLine] = useState<ChronyLine>(() => (e?.parsed ? normalized(d, e.parsed) : emptyLine(d)));
  const [errs, setErrs] = useState<Record<string, string>>({});
  const form = d.name === "refclock" ? [] : (d.forms?.[line.form ?? 0] ?? []);
  const driver = d.name === "refclock" ? d.drivers?.find((x) => x.name === line.args[0]) : undefined;
  const text = renderLine(line);
  const save = useMutation({
    mutationFn: () => {
      const ch: LineChange = e
        ? { op: "set", file: e.file, line: e.line, expect: e.text, value: line }
        : { op: "add", value: line };
      return unwrap(api.POST("/chrony/config/changes", { body: { changes: [ch] } }));
    },
    onSuccess: (cfg) => {
      toast.success(`${e ? "Changed" : "Added"} ${d.name} in the draft`, { description: text });
      onSaved(cfg);
      onClose();
    },
    onError: (x) => setErrs(fieldErrors(x)),
  });
  const setArg = (i: number, v: string) => setLine((l) => ({ ...l, args: l.args.map((a, j) => (j === i ? v : a)) }));
  const where = e
    ? `Changes ${shortPath(e.file)} line ${e.line} where it is${e.enabled ? "" : " (and enables it)"}.`
    : `Adds a line to ${shortPath(d.sources ? spec.own_sources : spec.own_conf)}${d.repeat === "once" ? " (or changes the line that counts, if there is one)" : ""}.`;
  const lineErr = errs[""];
  return (
    <Dialog
      open
      onOpenChange={(o) => !o && onClose()}
      wide
      title={
        <span>
          {e ? "Edit" : "Add"} <span className="mono">{d.name}</span>
        </span>
      }
      description={where}
      footer={
        <>
          <span className="mono mr-auto min-w-0 truncate text-[12px] text-fg-muted" title={text}>
            {text}
          </span>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button loading={save.isPending} onClick={() => save.mutate()}>
            Save to draft
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <Doc text={d.intro} />
        {d.syntax && <p className="mono text-[12px] text-fg-subtle">Syntax: {d.syntax}</p>}
        {d.note && <Callout tone="info">{d.note}</Callout>}
        {d.obsolete && <Callout tone="warn">{d.obsolete}</Callout>}
        {lineErr && <ErrorBox error={lineErr} />}

        {(d.forms?.length ?? 0) > 1 && (
          <Field label="Form" hint="The directive takes one of these argument lists.">
            <Select value={String(line.form ?? 0)} onChange={(ev) => setLine({ ...emptyLine(d, Number(ev.target.value)), options: line.options })}>
              {d.forms!.map((f, i) => (
                <option key={i} value={i}>
                  {d.name} {formLabel(f)}
                </option>
              ))}
            </Select>
          </Field>
        )}

        {d.name === "refclock" ? (
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="Driver" error={errs["args.0"]} hint={manualDoc(d.docs, line.args[0])?.description?.split("\n\n")[0]}>
              <Select
                value={line.args[0]}
                onChange={(ev) => setLine({ ...line, args: [ev.target.value, ""], driver_options: [] })}
              >
                {d.drivers?.map((x) => (
                  <option key={x.name} value={x.name}>
                    {x.name}
                  </option>
                ))}
              </Select>
            </Field>
            {driver?.param && (
              <Field label={`Parameter (${driver.param.name})`} error={errs["args.1"]} hint={argHint(driver.param)}>
                <ArgInput a={driver.param} value={line.args[1]} onChange={(v) => setArg(1, v)} label={driver.param.name} error={errs["args.1"]} />
              </Field>
            )}
            {(driver?.options?.length ?? 0) > 0 && (
              <div className="space-y-2 sm:col-span-2">
                <p className="label-caps">{driver!.name} options</p>
                {driver!.options!.map((o) => {
                  const cur = line.driver_options?.find((x) => x.name === o.name);
                  const k = `driver_options.${o.name}`;
                  return (
                    <div key={o.name} className="rounded-md border border-line p-2.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <Switch
                          checked={!!cur}
                          label={o.name}
                          onCheckedChange={(v) => setLine({ ...line, driver_options: setOpt(line.driver_options ?? [], o.name, v, cur?.value ?? "") })}
                        />
                        <span className="mono text-[13px]">:{o.name}</span>
                        {o.value && cur && (
                          <div className="w-48">
                            <ArgInput a={o.value} value={cur.value ?? ""} label={o.name} error={errs[k]} onChange={(v) => setLine({ ...line, driver_options: setOpt(line.driver_options ?? [], o.name, true, v) })} />
                          </div>
                        )}
                        {o.value && <span className="text-[11.5px] text-fg-subtle">{argHint(o.value)}</span>}
                      </div>
                      {errs[k] && <p className="mt-1 text-xs text-err">{errs[k]}</p>}
                      <OptDoc doc={manualDoc(d.docs, o.name, driver!.name)} />
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        ) : (
          form.length > 0 && (
            <div className="grid gap-3 sm:grid-cols-2">
              {form.map((a, i) => (
                <Field key={i} label={a.type === "keyword" ? `${a.literal}` : a.name} error={errs[`args.${i}`]} hint={[argHint(a), a.note].filter(Boolean).join(". ")}>
                  <ArgInput a={a} value={line.args[i] ?? ""} onChange={(v) => setArg(i, v)} label={a.name} error={errs[`args.${i}`]} />
                </Field>
              ))}
            </div>
          )
        )}

        {(d.options?.length ?? 0) > 0 && (
          <div className="space-y-2">
            <p className="label-caps">Options</p>
            {d.options!.map((o) => {
              const k = `options.${o.name}`;
              const vals = (line.options ?? []).filter((x) => x.name === o.name);
              const on = vals.length > 0;
              const doc = manualDoc(d.docs, o.name);
              return (
                <div key={o.name} className={cn("rounded-md border p-2.5", on ? "border-accent/40 bg-accent-soft/20" : "border-line")}>
                  <div className="flex flex-wrap items-center gap-2">
                    <Switch
                      checked={on}
                      label={o.name}
                      onCheckedChange={(v) => setLine({ ...line, options: setOpt(line.options ?? [], o.name, v, o.value ? "" : "") })}
                    />
                    <span className="mono text-[13px]">{o.name}</span>
                    {o.value && on && !o.repeat && (
                      <div className="w-56">
                        <ArgInput a={o.value} value={vals[0]?.value ?? ""} label={o.name} error={errs[k]} onChange={(v) => setLine({ ...line, options: setOpt(line.options ?? [], o.name, true, v) })} />
                      </div>
                    )}
                    {o.value && <span className="text-[11.5px] text-fg-subtle">{argHint(o.value)}</span>}
                  </div>
                  {o.value && on && o.repeat && (
                    <div className="mt-2 space-y-1.5">
                      {vals.map((x, i) => (
                        <div key={i} className="flex items-center gap-1.5">
                          <div className="w-56">
                            <ArgInput
                              a={o.value!}
                              value={x.value ?? ""}
                              label={`${o.name} ${i + 1}`}
                              onChange={(v) => {
                                let n = -1;
                                setLine({ ...line, options: (line.options ?? []).map((y) => (y.name === o.name && ++n === i ? { ...y, value: v } : y)) });
                              }}
                            />
                          </div>
                          <Button
                            size="sm"
                            variant="ghost"
                            aria-label="Remove this value"
                            onClick={() => {
                              let n = -1;
                              setLine({ ...line, options: (line.options ?? []).filter((y) => !(y.name === o.name && ++n === i)) });
                            }}
                          >
                            <Trash2 className="size-3.5" />
                          </Button>
                        </div>
                      ))}
                      <Button size="sm" variant="outline" onClick={() => setLine({ ...line, options: [...(line.options ?? []), { name: o.name, value: "" }] })}>
                        <Plus className="size-3.5" /> Another {o.name}
                      </Button>
                    </div>
                  )}
                  {errs[k] && <p className="mt-1 text-xs text-err">{errs[k]}</p>}
                  {doc ? <OptDoc doc={doc} /> : <p className="mt-1 text-[12px] text-fg-subtle">Described in the directive's text above.</p>}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </Dialog>
  );
}

/* ---------- A directive and its lines ---------- */

function DirectiveCard({
  d,
  entries,
  canEdit,
  pending,
  onEdit,
  onAdd,
  onOp,
}: {
  d: DirectiveDoc;
  entries: ConfEntry[];
  canEdit: boolean;
  pending: boolean;
  onEdit: (e: ConfEntry) => void;
  onAdd: () => void;
  onOp: (op: "enable" | "disable" | "remove", e: ConfEntry) => void;
}) {
  const [docOpen, setDocOpen] = useState(false);
  const used = activeCount(entries);
  const repeat = REPEAT_TEXT[d.repeat ?? ""];
  const set = entries.length > 0;
  return (
    <div className={cn("rounded-lg border", set ? "border-line bg-surface" : "border-line/70 bg-surface/40")}>
      <div className="flex flex-wrap items-center gap-2 px-3.5 py-2.5">
        <span className="mono text-[13.5px] font-semibold">{d.name}</span>
        {repeat && (
          <Tip content={repeat.tip}>
            <span className="cursor-help">
              <Badge>{repeat.label}</Badge>
            </span>
          </Tip>
        )}
        {used > 0 && <Badge tone="ok">{used === 1 ? "set" : `${used} in use`}</Badge>}
        {d.obsolete && <Badge tone="warn">obsolete</Badge>}
        {d.alias && <Badge>old name of {d.alias}</Badge>}
        <div className="ml-auto flex items-center gap-1">
          <Button size="sm" variant="ghost" onClick={() => setDocOpen(!docOpen)} title="The manual's text for this directive">
            <BookOpen className="size-3.5" />
          </Button>
          {d.url && (
            <a href={d.url} target="_blank" rel="noreferrer" className="inline-flex h-7 items-center px-1.5 text-fg-subtle hover:text-fg" title="chrony.conf(5) on chrony-project.org">
              <ExternalLink className="size-3.5" />
            </a>
          )}
          {canEdit && !d.obsolete && !d.alias && (d.repeat !== "once" || used === 0) && (
            <Button size="sm" variant="outline" disabled={pending} onClick={onAdd}>
              <Plus className="size-3.5" /> {d.repeat === "once" ? "Set" : "Add"}
            </Button>
          )}
        </div>
      </div>
      <div className="px-3.5 pb-2.5">
        {docOpen ? (
          <>
            <Doc text={d.description} />
            {d.syntax && <p className="mono mt-1 text-[12px] text-fg-subtle">Syntax: {d.syntax}</p>}
          </>
        ) : (
          <p className="line-clamp-2 text-[12.5px] text-fg-muted">{d.intro || d.obsolete}</p>
        )}
      </div>
      {entries.length > 0 && (
        <ul className="border-t border-line">
          {entries.map((e) => {
            const s = entryState(e);
            return (
              <li key={`${e.file}:${e.line}`} className="flex flex-wrap items-center gap-2 border-b border-line/60 px-3.5 py-1.5 last:border-b-0">
                <span className={cn("mono min-w-0 flex-1 break-all text-[12.5px]", (!e.enabled || !e.read || e.overridden_by) && "text-fg-subtle", !e.enabled && "line-through decoration-fg-subtle/50")}>
                  {e.text}
                </span>
                <Tip content={s.tip}>
                  <span className="cursor-help">
                    <Badge tone={s.tone}>{s.label}</Badge>
                  </span>
                </Tip>
                <span className="mono text-[11.5px] text-fg-subtle" title={e.file}>
                  {shortPath(e.file)}:{e.line}
                </span>
                {canEdit && (
                  <span className="flex items-center">
                    {e.parsed && (
                      <Button size="sm" variant="ghost" disabled={pending} onClick={() => onEdit(e)} title="Edit this line where it is">
                        <Pencil className="size-3.5" />
                      </Button>
                    )}
                    {e.enabled ? (
                      <Button size="sm" variant="ghost" disabled={pending} onClick={() => onOp("disable", e)} title="Comment the line out (it stays in the file and can be enabled again)">
                        <EyeOff className="size-3.5" />
                      </Button>
                    ) : (
                      <Button size="sm" variant="ghost" disabled={pending || !e.parsed} onClick={() => onOp("enable", e)} title="Uncomment the line">
                        <RotateCcw className="size-3.5" />
                      </Button>
                    )}
                    <Button size="sm" variant="ghost" disabled={pending} onClick={() => onOp("remove", e)} title="Remove the line (in a file EasyOpen5GS doesn't own it is commented out instead)">
                      <Trash2 className="size-3.5" />
                    </Button>
                  </span>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

/* ---------- NTS server certificates ---------- */

function NTSCerts({ canWrite, canAdvanced, ntpAddress }: { canWrite: boolean; canAdvanced: boolean; ntpAddress?: string }) {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["chrony-nts"], queryFn: () => unwrap(api.GET("/chrony/nts")) });
  const [issueOpen, setIssueOpen] = useState(false);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [del, setDel] = useState<string>();
  const [name, setName] = useState("ntp");
  const [names, setNames] = useState("");
  const [ips, setIps] = useState(ntpAddress ?? "");
  const [cert, setCert] = useState("");
  const [key, setKey] = useState("");
  const done = (what: string) => {
    toast.success(what);
    qc.invalidateQueries({ queryKey: ["chrony-nts"] });
    setIssueOpen(false);
    setUploadOpen(false);
    setDel(undefined);
  };
  const split = (s: string) => s.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean);
  const issue = useMutation({
    mutationFn: () => unwrap(api.POST("/chrony/nts/issue", { body: { name, dns_names: split(names), ips: split(ips) } })),
    onSuccess: (c) => done(`Certificate ${c.name} issued`),
  });
  const upload = useMutation({
    mutationFn: () => unwrap(api.POST("/chrony/nts", { body: { name, cert, key } })),
    onSuccess: (c) => done(`Certificate ${c.name} installed`),
  });
  const remove = useMutation({
    mutationFn: (n: string) => unwrap(api.DELETE("/chrony/nts/{name}", { params: { path: { name: n } } })),
    onSuccess: () => done("Certificate removed"),
    onError: (e) => toast.error(errorMessage(e)),
  });
  const certs = q.data ?? [];
  return (
    <Card>
      <CardHeader
        title="NTS server certificates"
        description="Network Time Security (NTS) lets clients authenticate this host's time. chronyd needs a certificate and key: ntsservercert and ntsserverkey may name only the files kept here (/etc/chrony/nts)."
        actions={
          canWrite && (
            <>
              <Button size="sm" variant="outline" onClick={() => setIssueOpen(true)}>
                <ShieldCheck className="size-3.5" /> Issue from the appliance CA
              </Button>
              {canAdvanced && (
                <Button size="sm" variant="outline" onClick={() => setUploadOpen(true)}>
                  <Upload className="size-3.5" /> Upload
                </Button>
              )}
            </>
          )
        }
      />
      <ErrorBox error={q.error} className="m-3" />
      {certs.length === 0 ? (
        <p className="px-4 py-3 text-[13px] text-fg-muted">No certificate. Issue or upload one, then add ntsservercert and ntsserverkey lines naming its files.</p>
      ) : (
        <ul>
          {certs.map((c) => (
            <li key={c.name} className="flex flex-wrap items-center gap-2 border-b border-line/60 px-4 py-2 last:border-b-0">
              <KeyRound className="size-3.5 text-fg-subtle" />
              <span className="font-medium">{c.name}</span>
              <span className="text-[12px] text-fg-muted">{[...(c.dns_names ?? []), ...(c.ips ?? [])].join(", ")}</span>
              <span className="text-[12px] text-fg-subtle">until {new Date(c.not_after).toLocaleDateString()}</span>
              {!c.key_ok && <Badge tone="err">key missing or not matching</Badge>}
              <span className="mono ml-auto text-[11.5px] text-fg-subtle">
                {c.cert_path} · {c.key_path}
              </span>
              {canWrite && (
                <Button size="sm" variant="ghost" onClick={() => setDel(c.name)} title="Remove (refused while a chrony line names it)">
                  <Trash2 className="size-3.5" />
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      {issueOpen && (
        <Dialog
          open
          onOpenChange={setIssueOpen}
          title="Issue an NTS certificate"
          description="Signed by the appliance CA, valid 397 days. NTS clients must trust that CA (Settings, HTTPS certificate, has it for download) and must be given one of these names or addresses."
          footer={
            <>
              <Button variant="ghost" onClick={() => setIssueOpen(false)}>
                Cancel
              </Button>
              <Button loading={issue.isPending} onClick={() => issue.mutate()}>
                Issue and install
              </Button>
            </>
          }
        >
          <div className="space-y-3">
            <ErrorBox error={issue.error} />
            <Field label="Name" hint="Lower-case letters, digits and dashes: the files are <name>.crt and <name>.key.">
              <Input className="mono" value={name} onChange={(e) => setName(e.target.value.trim())} />
            </Field>
            <Field label="DNS names" hint="Names clients use for this server, separated by spaces or commas.">
              <Input className="mono" value={names} placeholder="ntp.example.net" onChange={(e) => setNames(e.target.value)} />
            </Field>
            <Field label="IP addresses" hint="Addresses clients use (the NTP service address, for one).">
              <Input className="mono" value={ips} placeholder="192.0.2.40" onChange={(e) => setIps(e.target.value)} />
            </Field>
          </div>
        </Dialog>
      )}
      {uploadOpen && (
        <Dialog
          open
          wide
          onOpenChange={setUploadOpen}
          title="Upload an NTS certificate"
          description="A PEM certificate chain (the server's certificate first) and its private key. They must match, be valid now and name the server (subject alternative names). The key is readable by chronyd only."
          footer={
            <>
              <Button variant="ghost" onClick={() => setUploadOpen(false)}>
                Cancel
              </Button>
              <Button loading={upload.isPending} onClick={() => upload.mutate()}>
                Install
              </Button>
            </>
          }
        >
          <div className="space-y-3">
            <ErrorBox error={upload.error} />
            <Field label="Name" hint="Lower-case letters, digits and dashes: the files are <name>.crt and <name>.key.">
              <Input className="mono" value={name} onChange={(e) => setName(e.target.value.trim())} />
            </Field>
            <Field label="Certificate chain (PEM)">
              <Textarea className="mono h-32 text-[11.5px]" value={cert} onChange={(e) => setCert(e.target.value)} placeholder="-----BEGIN CERTIFICATE-----" />
            </Field>
            <Field label="Private key (PEM)">
              <Textarea className="mono h-24 text-[11.5px]" value={key} onChange={(e) => setKey(e.target.value)} placeholder="-----BEGIN PRIVATE KEY-----" />
            </Field>
          </div>
        </Dialog>
      )}
      <Confirm open={!!del} onOpenChange={(o) => !o && setDel(undefined)} title={`Remove the certificate ${del ?? ""}?`} danger confirmLabel="Remove" loading={remove.isPending} onConfirm={() => del && remove.mutate(del)}>
        Its certificate and key files are deleted. chronyd refuses this while an ntsservercert or ntsserverkey line names them.
      </Confirm>
    </Card>
  );
}

/* ---------- The view ---------- */

export function ChronySettingsPanel({ canWrite, canAdvanced, busy }: { canWrite: boolean; canAdvanced: boolean; busy?: boolean }) {
  const qc = useQueryClient();
  const spec = useQuery({ queryKey: ["chrony-spec"], queryFn: () => unwrap(api.GET("/chrony/spec")), staleTime: Infinity, gcTime: Infinity });
  const cfg = useQuery({ queryKey: ["chrony-config"], queryFn: () => unwrap(api.GET("/chrony/config")) });
  const groups = useMemo(() => (spec.data ? byGroup(spec.data, cfg.data) : new Map<string, DirectiveDoc[]>()), [spec.data, cfg.data]);
  const [group, setGroup] = useState("Time sources");
  const [filter, setFilter] = useState("");
  const [onlySet, setOnlySet] = useState(false);
  const [editing, setEditing] = useState<Target>();
  const [removing, setRemoving] = useState<ConfEntry>();

  const saved = (c: ChronyConfig | undefined) => {
    if (c) qc.setQueryData(["chrony-config"], c);
    else qc.invalidateQueries({ queryKey: ["chrony-config"] });
    qc.invalidateQueries({ queryKey: ["component", "chrony"] });
    qc.invalidateQueries({ queryKey: ["components"] });
    qc.invalidateQueries({ queryKey: ["file", "chrony"] });
  };
  const op = useMutation({
    mutationFn: ({ op, e }: { op: "enable" | "disable" | "remove"; e: ConfEntry }) =>
      unwrap(api.POST("/chrony/config/changes", { body: { changes: [{ op, file: e.file, line: e.line, expect: e.text }] } })),
    onSuccess: (c, v) => {
      toast.success(`${v.op === "remove" ? "Removed" : v.op === "enable" ? "Enabled" : "Commented out"} in the draft`, { description: v.e.text });
      saved(c);
      setRemoving(undefined);
    },
    onError: (e) => toast.error(errorMessage(e)),
  });

  if (spec.isLoading || cfg.isLoading) {
    return (
      <div className="grid h-64 place-items-center">
        <Spinner />
      </div>
    );
  }
  if (spec.error || cfg.error) return <ErrorBox error={spec.error ?? cfg.error} className="m-5" />;
  const sp = spec.data!;
  const c = cfg.data!;
  const list = (groups.get(group) ?? [])
    .map((d) => ({ d, entries: entriesOf(c, d) }))
    .filter(({ d, entries }) => (!onlySet || entries.length > 0) && (!filter || d.name.includes(filter.toLowerCase()) || d.intro.toLowerCase().includes(filter.toLowerCase())));
  const setCount = (g: string) => (groups.get(g) ?? []).filter((d) => activeCount(entriesOf(c, d)) > 0).length;
  const edit = canWrite && !busy;
  const ownFile = (p: string) => p === sp.own_conf || p === sp.own_sources || p === sp.ntp_role_file;
  const unread = c.files.filter((f) => !f.read);

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-wrap items-center justify-center gap-3 border-b border-line px-4 py-2">
        <Segmented<string>
          value={group}
          onChange={setGroup}
          options={sp.groups.map((g) => ({ value: g, label: <>{g.replace(/ \(RTC\)$/, "")}{setCount(g) > 0 && <span className="text-fg-subtle">· {setCount(g)}</span>}</> }))}
        />
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-5xl space-y-3 p-5">
          {(c.ntp.address || c.ntp.draft) && (
            <Callout tone="info" title="NTP service for the base stations">
              {c.ntp.address ? (
                <>
                  The core plan serves NTP at <span className="mono">{c.ntp.address}</span>
                  {c.ntp.mode === "l3" ? " (its own /32, advertised over OSPF)" : " (an address on the RAN-facing interface)"}; the firewall opens UDP 123 there (and TCP 4460 for NTS). Its <span className="mono">allow</span> line is in{" "}
                  <span className="mono">{shortPath(c.ntp.file)}</span>, which the core deployment writes: narrow who is served with allow and deny lines here (they go to{" "}
                  <span className="mono">{shortPath(sp.own_conf)}</span>, read after it, so they win for the same network).
                </>
              ) : (
                <>
                  The saved core plan has the NTP service address <span className="mono">{c.ntp.draft}</span>; it is served once the plan is deployed.
                </>
              )}
              {c.ntp.address && c.ntp.draft !== c.ntp.address && <> The saved plan changes it to <span className="mono">{c.ntp.draft || "none"}</span> at the next deployment.</>}
            </Callout>
          )}
          {(c.stale ?? []).map((p) => (
            <div key={p} className="overflow-hidden rounded-md border border-warn/30">
              <p className="bg-warn-soft px-4 pt-1.5 text-[12.5px] font-medium text-warn">
                {shortPath(p)}: shown as the draft has it, without the hand edit made to the live file since.
              </p>
              <StaleDraftBanner component="chrony" path={p} canWrite={canWrite} onDone={() => saved(undefined)} />
            </div>
          ))}
          {c.draft.length > 0 && (
            <Callout tone="warn">
              The draft changes {c.draft.map(shortPath).join(", ")}: what you see is the configuration once it is applied. Review & apply (below) shows the diff; chronyd checks the files before they are applied.
            </Callout>
          )}

          <div className="flex flex-wrap items-center gap-3">
            <div className="relative min-w-56 flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-subtle" />
              <Input className="h-8 pl-8" value={filter} placeholder={`Find a directive in ${group}…`} onChange={(e) => setFilter(e.target.value)} />
            </div>
            <label className="flex items-center gap-2 text-[12.5px] text-fg-muted">
              <Switch checked={onlySet} onCheckedChange={setOnlySet} label="Only directives with lines" /> Only directives with lines
            </label>
          </div>

          {group === "NTP server" && <NTSCerts canWrite={edit} canAdvanced={canAdvanced} ntpAddress={c.ntp.address} />}

          {list.length === 0 ? (
            <p className="py-6 text-center text-[13px] text-fg-muted">No directive matches.</p>
          ) : (
            list.map(({ d, entries }) => (
              <DirectiveCard
                key={d.name}
                d={d}
                entries={entries}
                canEdit={edit}
                pending={op.isPending}
                onEdit={(e) => setEditing({ entry: e, directive: d })}
                onAdd={() => setEditing({ directive: d })}
                onOp={(o, e) => (o === "remove" ? setRemoving(e) : op.mutate({ op: o, e }))}
              />
            ))
          )}

          {(unread.length > 0 || (c.external ?? []).length > 0) && (
            <p className="pt-2 text-[12px] text-fg-subtle">
              {unread.length > 0 && <>Files chronyd doesn&apos;t read (nothing includes them): {unread.map((f) => shortPath(f.path)).join(", ")}. </>}
              {(c.external ?? []).length > 0 && <>Also read, not shown here: {(c.external ?? []).join(", ")}.</>}
            </p>
          )}
        </div>
      </div>

      {editing && <LineEditor target={editing} spec={sp} onClose={() => setEditing(undefined)} onSaved={saved} />}
      <Confirm
        open={!!removing}
        onOpenChange={(o) => !o && setRemoving(undefined)}
        title="Remove this line?"
        danger
        confirmLabel="Remove"
        loading={op.isPending}
        onConfirm={() => removing && op.mutate({ op: "remove", e: removing })}
      >
        <span className="mono block break-all">{removing?.text}</span>
        <span className="mt-2 block">
          {removing && ownFile(removing.file)
            ? `It is deleted from ${shortPath(removing.file)} in the draft.`
            : `${removing ? shortPath(removing.file) : "The file"} isn't EasyOpen5GS's: the line is commented out in the draft, so it can be enabled again.`}
        </span>
      </Confirm>
    </div>
  );
}
