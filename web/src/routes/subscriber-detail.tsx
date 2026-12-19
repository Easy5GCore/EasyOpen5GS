// One subscriber: every Open5GS field in sections (SubscriberEditor), the
// stored keys with an audited Reveal, what the HSS last saw, and Save /
// Discard in the bottom bar. /subscribers/new creates one, from a template
// (?template=voice) or as a copy of another SIM's profile (?from=<imsi>).
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, useBlocker, useNavigate, useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Activity, ArrowLeft, Copy, Eye, EyeOff, KeyRound, Radio, Save, Trash2, Undo2, UserRound, UserRoundPlus, Zap } from "lucide-react";
import { useCan } from "@/lib/auth";
import { api, unwrap, type Subscriber, type SubscriberKeys } from "@/lib/api";
import { fmtRelative } from "@/lib/utils";
import {
  TEMPLATES,
  checkForm,
  fieldErrors,
  fmtRate,
  formFrom,
  fromTemplate,
  profileOf,
  sliceLabel,
  toInput,
  type SubForm,
} from "@/lib/subscribers";
import { Page } from "@/components/layout/AppShell";
import { Badge, Button, Callout, Card, CardHeader, Confirm, Dot, ErrorBox, PageActionBar, PageHeader, Segmented, Spinner } from "@/components/ui";
import { SubscriberEditor } from "@/components/subscribers/SubscriberEditor";
import { useCoreOffer } from "@/components/subscribers/parts";
import { useDeviceNames } from "@/components/subscribers/useDeviceNames";
import { useRAN } from "@/components/ran/parts";
import { deviceOf } from "@/lib/device";
import { LiveCard } from "@/components/subscribers/LiveCard";
import { RestartMobility } from "@/components/subscribers/RestartMobility";

export function SubscriberDetailPage() {
  const { imsi } = useParams({ strict: false }) as { imsi: string };
  return imsi === "new" ? <NewSubscriber /> : <EditSubscriber imsi={imsi} />;
}

/** useForm holds the form, its saved state, and the leave-without-saving guard. */
function useForm() {
  const [f, setF] = useState<SubForm>();
  const [base, setBase] = useState<string>();
  const [touched, setTouched] = useState(false);
  const leaving = useRef(false);
  const dirty = useMemo(() => !!f && base !== undefined && JSON.stringify(f) !== base, [f, base]);
  const blocker = useBlocker({
    shouldBlockFn: () => dirty && !leaving.current,
    enableBeforeUnload: () => dirty && !leaving.current,
    disabled: !dirty,
    withResolver: true,
  });
  const load = (w: SubForm) => {
    setF(w);
    setBase(JSON.stringify(w));
    setTouched(false);
  };
  const set = (fn: (x: SubForm) => void) =>
    setF((cur) => {
      const n = structuredClone(cur!);
      fn(n);
      return n;
    });
  return { f, set, load, dirty, touched, setTouched, blocker, leaving };
}

function LeaveGuard({ blocker }: { blocker: ReturnType<typeof useForm>["blocker"] }) {
  return (
    <Confirm
      open={blocker.status === "blocked"}
      onOpenChange={(v) => !v && blocker.reset?.()}
      title="Leave without saving?"
      confirmLabel="Discard changes"
      danger
      onConfirm={() => blocker.proceed?.()}
    >
      Your changes to this subscriber are not saved and will be lost.
    </Confirm>
  );
}

function EditSubscriber({ imsi }: { imsi: string }) {
  const can = useCan();
  const writable = can("subscribers.write");
  const qc = useQueryClient();
  const navigate = useNavigate();
  const sub = useQuery({ queryKey: ["subscriber", imsi], queryFn: () => unwrap(api.GET("/subscribers/{imsi}", { params: { path: { imsi } } })) });
  const { f, set, load, dirty, touched, setTouched, blocker, leaving } = useForm();
  const [hint, setHint] = useState("");
  const [del, setDel] = useState(false);

  useEffect(() => {
    if (sub.data && !f) load(formFrom(sub.data));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sub.data, f]);

  const save = useMutation({
    mutationFn: (x: SubForm) => unwrap(api.PUT("/subscribers/{imsi}", { params: { path: { imsi } }, body: toInput(x) })),
    onSuccess: (s) => {
      qc.setQueryData(["subscriber", imsi], s);
      void qc.invalidateQueries({ queryKey: ["subscribers"] });
      load(formFrom(s));
      setHint(s.restart_hint ?? "");
      toast.success("Subscriber saved");
    },
  });
  const remove = useMutation({
    mutationFn: () => unwrap(api.DELETE("/subscribers/{imsi}", { params: { path: { imsi } } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["subscribers"] });
      toast.success(`Subscriber ${imsi} deleted`);
      leaving.current = true;
      void navigate({ to: "/subscribers" });
    },
  });

  if (!sub.data || !f) {
    return (
      <Page>
        <BackLink />
        <ErrorBox error={sub.error} />
        {!sub.error && <Spinner />}
      </Page>
    );
  }
  const s = sub.data;
  const errors = { ...(touched ? checkForm(f, false) : {}), ...(dirty ? {} : fieldErrors(save.error)) };
  const main = (s.slices ?? []).find((x) => x.default) ?? s.slices?.[0];
  const barred = s.subscriber_status === 1;

  return (
    <Page>
      <BackLink />
      <PageHeader
        icon={<UserRound className="size-4.5" />}
        title={imsi}
        description={
          <span className="break-words">
            {(s.msisdn ?? []).length ? `MSISDN ${(s.msisdn ?? []).join(", ")} · ` : ""}
            {(main?.sessions ?? []).map((x) => x.dnn).join(", ") || "no data network"}
            {main ? ` · slice ${sliceLabel(main.sst, main.sd)}` : ""}
            {` · UE-AMBR ↑${fmtRate(s.ambr?.uplink)} ↓${fmtRate(s.ambr?.downlink)}`}
          </span>
        }
        actions={
          <>
            {barred && <Badge tone="warn">barred</Badge>}
            {can("speedtests.read") && (
              <Button
                variant="outline"
                size="sm"
                title="Every speed test this phone ran, with its summary"
                onClick={() => void navigate({ to: "/speedtests", search: { imsi } })}
              >
                <Zap className="size-3.5" /> Speed tests
              </Button>
            )}
            {can("iperf.read") && (
              <Button
                variant="outline"
                size="sm"
                title="Every iperf3 test this phone ran, with its RAT and summary"
                onClick={() => void navigate({ to: "/speedtests/iperf", search: { imsi } })}
              >
                <Activity className="size-3.5" /> iperf3
              </Button>
            )}
            {writable && (
              <Button
                variant="outline"
                size="sm"
                title="A new subscriber with this profile: slices, data networks, QoS and status"
                onClick={() => void navigate({ href: `/subscribers/new?from=${encodeURIComponent(imsi)}` })}
              >
                <Copy className="size-3.5" /> Copy profile
              </Button>
            )}
            {writable && (
              <Button variant="outline" size="sm" onClick={() => setDel(true)}>
                <Trash2 className="size-3.5 text-err" /> Delete
              </Button>
            )}
          </>
        }
      />
      {hint && <RestartMobility reason={`data networks of ${imsi} changed`} onDismiss={() => setHint("")} className="mb-4" />}
      <ErrorBox error={save.error} className="mb-4" />
      <div className="space-y-4">
        <LiveCard imsi={imsi} />
        <div className="grid min-w-0 gap-4 xl:grid-cols-2">
          <KeysCard s={s} writable={can("subscribers.keys")} />
          <SeenCard s={s} />
        </div>
        <fieldset disabled={!writable} className="min-w-0">
          <SubscriberEditor f={f} set={set} errors={errors} creating={false} stored={{ k: s.has_k, opc: s.has_opc, op: s.has_op }} />
        </fieldset>
      </div>
      <PageActionBar>
        {!writable && <Badge>read-only</Badge>}
        {dirty && (
          <Badge tone="warn">
            <Dot tone="warn" /> unsaved changes
          </Badge>
        )}
        {writable && dirty && (
          <Button variant="ghost" size="sm" onClick={() => load(formFrom(s))} disabled={save.isPending}>
            <Undo2 className="size-3.5" /> Discard
          </Button>
        )}
        {writable && (
          <Button
            variant="primary"
            size="sm"
            disabled={!dirty}
            loading={save.isPending}
            onClick={() => {
              setTouched(true);
              if (Object.keys(checkForm(f, false)).length === 0) save.mutate(f);
              else toast.error("Fix the fields marked in red first");
            }}
          >
            <Save className="size-3.5" /> Save
          </Button>
        )}
      </PageActionBar>
      <Confirm open={del} onOpenChange={setDel} title={`Delete subscriber ${imsi}?`} confirmLabel="Delete" danger loading={remove.isPending} onConfirm={() => remove.mutate()}>
        <p>
          The SIM can no longer attach. A phone attached now keeps working until it detaches or the MME/AMF restarts. The keys are gone for good: you need
          the SIM sheet to add it again.
        </p>
        <ErrorBox error={remove.error} className="mt-3" />
      </Confirm>
      <LeaveGuard blocker={blocker} />
    </Page>
  );
}

function NewSubscriber() {
  const can = useCan();
  const writable = can("subscribers.write");
  const qc = useQueryClient();
  const navigate = useNavigate();
  const offer = useCoreOffer();
  const params = new URLSearchParams(typeof location === "undefined" ? "" : location.search);
  const from = params.get("from") ?? "";
  const [template, setTemplate] = useState(params.get("template") ?? (from ? "" : "data"));
  const src = useQuery({
    queryKey: ["subscriber", from],
    enabled: !!from,
    queryFn: () => unwrap(api.GET("/subscribers/{imsi}", { params: { path: { imsi: from } } })),
  });
  const { f, set, load, dirty, touched, setTouched, blocker, leaving } = useForm();
  const slice = offer.slices[0] ?? { sst: 1, sd: "" };

  useEffect(() => {
    if (f) return;
    if (from) {
      if (src.data) load(profileOf(src.data));
    } else if (offer.settled) {
      load(fromTemplate(template || "data", offer.dnns, slice));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [f, from, src.data, offer.settled]);

  const create = useMutation({
    mutationFn: (x: SubForm) => unwrap(api.POST("/subscribers", { body: toInput(x, true) })),
    onSuccess: (s) => {
      qc.setQueryData(["subscriber", s.imsi], s);
      void qc.invalidateQueries({ queryKey: ["subscribers"] });
      toast.success(`Subscriber ${s.imsi} added`);
      leaving.current = true;
      void navigate({ to: "/subscribers/$imsi", params: { imsi: s.imsi }, replace: true });
    },
  });

  if (!f) {
    return (
      <Page>
        <BackLink />
        <ErrorBox error={src.error} />
        {!src.error && <Spinner />}
      </Page>
    );
  }
  const errors = { ...(touched ? checkForm(f, true) : {}), ...fieldErrors(create.error) };
  /** Switching template keeps what identifies the SIM, replaces the profile. */
  const pick = (id: string) => {
    setTemplate(id);
    const t = fromTemplate(id, offer.dnns, slice);
    set((x) => {
      const keep = { imsi: x.imsi, msisdn: x.msisdn, imeisv: x.imeisv, k: x.k, opc: x.opc, useOp: x.useOp, amf: x.amf, sqn: x.sqn };
      Object.assign(x, t, keep);
    });
  };

  return (
    <Page>
      <BackLink />
      <PageHeader
        icon={<UserRoundPlus className="size-4.5" />}
        title={from ? `New subscriber like ${from}` : "New subscriber"}
        description={
          from
            ? "The profile (status, rates, slices, data networks, QoS and PCC rules) is copied; give the new SIM its IMSI and keys. Fixed addresses are not copied."
            : "Give the SIM's IMSI and keys from its sheet; start from a template and adjust anything below."
        }
      />
      {!from && (
        <div className="mb-4 flex flex-col items-center gap-1.5">
          <Segmented value={template} onChange={pick} options={TEMPLATES.map((t) => ({ value: t.id, label: t.title, title: t.description }))} />
          <p className="text-center text-xs text-fg-muted">{TEMPLATES.find((t) => t.id === template)?.description}</p>
        </div>
      )}
      {!offer.loaded && offer.settled && (
        <Callout tone="warn" className="mb-4" title="No core settings yet">
          The core is not set up, so the data networks and slices below are Open5GS defaults. Make sure they match the core you deploy.
        </Callout>
      )}
      {!writable && (
        <Callout tone="warn" className="mb-4" title="Read-only">
          Your role cannot add subscribers.
        </Callout>
      )}
      <ErrorBox error={create.error} className="mb-4" />
      <fieldset disabled={!writable} className="min-w-0">
        <SubscriberEditor f={f} set={set} errors={errors} creating />
      </fieldset>
      <PageActionBar>
        {dirty && (
          <Badge tone="warn">
            <Dot tone="warn" /> not saved
          </Badge>
        )}
        <Button variant="ghost" size="sm" onClick={() => void navigate({ to: "/subscribers" })}>
          Cancel
        </Button>
        {writable && (
          <Button
            variant="primary"
            size="sm"
            loading={create.isPending}
            onClick={() => {
              setTouched(true);
              if (Object.keys(checkForm(f, true)).length === 0) create.mutate(f);
              else toast.error("Fix the fields marked in red first");
            }}
          >
            <Save className="size-3.5" /> Add subscriber
          </Button>
        )}
      </PageActionBar>
      <LeaveGuard blocker={blocker} />
    </Page>
  );
}

function BackLink() {
  return (
    <Link to="/subscribers" className="mb-3 inline-flex items-center gap-1 text-[12.5px] text-fg-muted hover:text-fg">
      <ArrowLeft className="size-3.5" /> Subscribers
    </Link>
  );
}

/** KeysCard shows which keys are stored, masked, with Reveal (audited). */
function KeysCard({ s, writable }: { s: Subscriber; writable: boolean }) {
  const [keys, setKeys] = useState<SubscriberKeys>();
  const reveal = useMutation({
    mutationFn: () => unwrap(api.GET("/subscribers/{imsi}/keys", { params: { path: { imsi: s.imsi } } })),
    onSuccess: setKeys,
  });
  const rows: { label: string; help: string; has: boolean; value?: string }[] = [
    { label: "K", help: "The SIM's secret key.", has: s.has_k, value: keys?.k },
    { label: "OPc", help: "The operator key combined with K.", has: s.has_opc, value: keys?.opc },
    ...(s.has_op ? [{ label: "OP", help: "The operator key as entered.", has: true, value: keys?.op }] : []),
    { label: "AMF", help: "Authentication management field.", has: true, value: keys?.amf ?? s.amf },
    { label: "SQN", help: "The sequence number the HSS/UDM uses next.", has: true, value: String(s.sqn) },
  ];
  return (
    <Card className="min-w-0">
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <KeyRound className="size-4 text-accent" /> SIM keys
          </span>
        }
        description="Stored in MongoDB for authentication. Revealing them is recorded in the audit log."
        actions={
          writable &&
          (keys ? (
            <Button size="sm" variant="ghost" onClick={() => setKeys(undefined)}>
              <EyeOff className="size-3.5" /> Hide
            </Button>
          ) : (
            <Button size="sm" variant="outline" loading={reveal.isPending} onClick={() => reveal.mutate()}>
              <Eye className="size-3.5" /> Reveal
            </Button>
          ))
        }
      />
      <ErrorBox error={reveal.error} className="mx-4 mt-3" />
      <dl className="grid gap-x-6 gap-y-2 px-4 py-3 text-[13px] sm:grid-cols-[6rem_minmax(0,1fr)]">
        {rows.map((r) => (
          <div key={r.label} className="contents">
            <dt className="text-fg-muted" title={r.help}>
              {r.label}
            </dt>
            <dd className="mono min-w-0 break-all">
              {!r.has ? (
                <span className="text-fg-subtle">not stored</span>
              ) : r.value !== undefined && (keys || r.label === "AMF" || r.label === "SQN") ? (
                r.value
              ) : (
                <span className="text-fg-subtle">{"•".repeat(16)}</span>
              )}
            </dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

/** SeenCard shows what the HSS last recorded about the SIM (read-only). */
function SeenCard({ s }: { s: Subscriber }) {
  const names = useDeviceNames();
  const ran = useRAN();
  const livePei = ran.data?.ues?.find((u) => u.imsi === s.imsi && u.pei)?.pei;
  const device = deviceOf(s.imeisv, livePei, names, s.imsi);
  const rows: { label: string; help: string; value: ReactNode }[] = [
    {
      label: "Last MME",
      help: "The MME that last registered this SIM over S6a (Update-Location). Empty for 5G-only SIMs.",
      value: s.mme_host ? s.mme_host : <span className="text-fg-subtle">never</span>,
    },
    { label: "Realm", help: "The Diameter realm of that MME.", value: s.mme_realm || <span className="text-fg-subtle">—</span> },
    {
      label: "Seen",
      help: "When that MME registered the SIM.",
      value: s.mme_seen ? (
        <span title={s.mme_seen}>
          {fmtRelative(s.mme_seen)} <span className="text-fg-subtle">· {new Date(s.mme_seen).toLocaleString()}</span>
        </span>
      ) : (
        <span className="text-fg-subtle">never</span>
      ),
    },
    {
      label: "Purged",
      help: "Purge-UE: the MME dropped the SIM's context (it detached long ago); the next attach registers it again.",
      value: s.purge_flag ? <Badge tone="neutral">purged by the MME</Badge> : <span className="text-fg-subtle">no</span>,
    },
    {
      label: "Device",
      help: "The phone: its name from EasyIMS (the SIP User-Agent of its registration, kept per IMSI and per TAC), else its TAC.",
      value: device ? (
        <span title={device.tip} className={device.stale ? "italic text-fg-muted" : undefined}>
          {device.label}
          {device.stale && <span className="ml-2 text-fg-subtle">· stale</span>}
        </span>
      ) : (
        <span className="text-fg-subtle">unknown</span>
      ),
    },
    { label: "IMEISV", help: "The phone the SIM was last seen in.", value: s.imeisv || <span className="text-fg-subtle">not seen</span> },
  ];
  return (
    <Card className="min-w-0">
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <Radio className="size-4 text-accent" /> Last seen by the HSS
          </span>
        }
        description="Written by the core when the SIM attaches over 4G; read-only here."
      />
      <dl className="grid gap-x-6 gap-y-2 px-4 py-3 text-[13px] sm:grid-cols-[6rem_minmax(0,1fr)]">
        {rows.map((r) => (
          <div key={r.label} className="contents">
            <dt className="text-fg-muted" title={r.help}>
              {r.label}
            </dt>
            <dd className="mono min-w-0 break-all">{r.value}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}
