// Administration → Owner: whether an EasyManager owns this core, the owner
// code that gives the core to one, the owner record, and Release.
import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { KeyRound, RefreshCw, Router, Trash2, Unlink } from "lucide-react";
import { api, errorMessage } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { fmtRelative, fmtTime } from "@/lib/utils";
import {
  CODE_STATE_TONES,
  OWNED_AREA_TERMS,
  codeTimeLeft,
  managerURL,
  type OwnedArea,
  type OwnerCodeInfo,
  type OwnerNewCode,
} from "@/lib/owner";
import { Page } from "@/components/layout/AppShell";
import { Badge, Button, Callout, Card, CardHeader, Confirm, ErrorBox, Field, Input, PageHeader, Spinner, Tip } from "@/components/ui";
import { CopyButton } from "@/components/apidocs/common";
import { OpenManagerButton } from "@/components/owner/Managed";
import { ownerKey, useOwner } from "@/components/owner/useOwner";

function useNow(every = 1000) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), every);
    return () => clearInterval(t);
  }, [every]);
  return now;
}

function Facts({ items }: { items: [string, React.ReactNode][] }) {
  return (
    <dl className="grid grid-cols-[10rem_1fr] gap-x-4 gap-y-1.5 px-4 py-3 text-sm">
      {items.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className="text-fg-muted">{k}:</dt>
          <dd className="min-w-0 break-words">{v}</dd>
        </div>
      ))}
    </dl>
  );
}

function problemOf(r: { error?: unknown; response: Response }): string {
  const e = r.error as { detail?: string; title?: string } | undefined;
  return e?.detail || e?.title || r.response.statusText || `HTTP ${r.response.status}`;
}

function CodeFacts({ c }: { c: OwnerCodeInfo }) {
  const left = codeTimeLeft(c, useNow());
  const s = CODE_STATE_TONES[c.state];
  return (
    <Facts
      items={[
        [
          "State",
          <span key="s" className="inline-flex items-center gap-1.5">
            <Tip content={s.help}>
              <Badge tone={s.tone}>{s.label}</Badge>
            </Tip>
            {left && <span className="text-fg-muted">{left}</span>}
          </span>,
        ],
        ["Address", <span key="a" className="mono">{c.address}</span>],
        ["Certificate", <span key="f" className="mono text-[12px] break-all">{c.fingerprint}</span>],
        ["Made", <span key="m" title={fmtTime(c.created_at)}>{fmtRelative(c.created_at)}{c.created_by ? ` by ${c.created_by}` : ""}</span>],
        ...(c.contacted_by ? ([["Contacted By", `${c.contacted_by.name}${c.contacted_at ? ` (${fmtRelative(c.contacted_at)})` : ""}`]] as [string, React.ReactNode][]) : []),
        ...(c.failures ? ([["Wrong Attempts", `${c.failures} Of 5`]] as [string, React.ReactNode][]) : []),
      ]}
    />
  );
}

function CodePanel({ code }: { code: OwnerCodeInfo | undefined }) {
  const qc = useQueryClient();
  const [made, setMade] = useState<OwnerNewCode>();
  const [address, setAddress] = useState("");
  const [askAddress, setAskAddress] = useState(false);
  const [revoking, setRevoking] = useState(false);
  const refresh = () => void qc.invalidateQueries({ queryKey: ownerKey });
  const make = useMutation({
    mutationFn: async () => {
      const r = await api.POST("/owner/code", { body: address.trim() ? { address: address.trim() } : {} });
      if (!r.response.ok || !r.data) {
        if ((r.error as { code?: string } | undefined)?.code === "owner.address_needed") setAskAddress(true);
        throw new Error(problemOf(r));
      }
      return r.data;
    },
    onSuccess: (c) => {
      setMade(c);
      setAskAddress(false);
    },
    onSettled: refresh,
  });
  const revoke = useMutation({
    mutationFn: async () => {
      const r = await api.DELETE("/owner/code");
      if (!r.response.ok) throw new Error(problemOf(r));
    },
    onSuccess: () => {
      setMade(undefined);
      setRevoking(false);
      toast.success("The owner code is revoked.");
    },
    onError: (e) => toast.error(`Revoking failed: ${errorMessage(e)}`),
    onSettled: refresh,
  });
  const live = code && made && code.id === made.info.id ? code : made?.info ?? code;
  const open = live && (live.state === "waiting" || live.state === "contacted");
  const shown = made && live?.id === made.info.id && open ? made.code : "";
  return (
    <div>
      {shown ? (
        <div className="space-y-2 px-4 pt-3">
          <div className="flex items-center justify-between gap-2">
            <span className="text-[12.5px] font-medium">Owner Code: paste it into EasyManager. It is shown only now.</span>
            <CopyButton text={shown} label="Copy Code" />
          </div>
          <pre className="mono rounded-md border border-line bg-surface-2 px-3 py-2 text-[12.5px] leading-relaxed break-all whitespace-pre-wrap select-all">{shown}</pre>
        </div>
      ) : (
        live && (
          <p className="px-4 pt-3 text-[12.5px] text-fg-muted">
            {live.state === "used" ? "The last code was used." : "A code is shown only when it is made. Lost it? Make a new one: it replaces this one."}
          </p>
        )
      )}
      {live && <CodeFacts c={live} />}
      {askAddress && (
        <div className="px-4 pb-1">
          <Field label="Management Address" hint="The address EasyManager reaches this core on (this page came in on a loopback address).">
            <Input value={address} onChange={(e) => setAddress(e.target.value)} placeholder="192.0.2.10" className="mono max-w-64" />
          </Field>
        </div>
      )}
      <ErrorBox error={make.error?.message} className="mx-4 mb-2" />
      <div className="flex flex-wrap items-center gap-2 border-t border-line px-4 py-3">
        <Button variant={live ? "outline" : "primary"} size="sm" loading={make.isPending} onClick={() => make.mutate()}>
          {live ? <RefreshCw className="size-3.5" /> : <KeyRound className="size-3.5" />} {live ? "New Code" : "Make Owner Code"}
        </Button>
        {!askAddress && (
          <Button variant="ghost" size="sm" onClick={() => setAskAddress(true)}>
            Other Address
          </Button>
        )}
        {open && (
          <Button variant="ghost" size="sm" onClick={() => setRevoking(true)}>
            <Trash2 className="size-3.5" /> Revoke
          </Button>
        )}
        <span className="text-[12px] text-fg-muted">One use, valid one hour, burnt after 5 wrong attempts.</span>
      </div>
      <Confirm open={revoking} onOpenChange={setRevoking} title="Revoke the owner code?" confirmLabel="Revoke" loading={revoke.isPending} onConfirm={() => revoke.mutate()}>
        The code stops working at once; an EasyManager that has not claimed the core yet can't any more.
      </Confirm>
    </div>
  );
}

export function OwnerPage() {
  const q = useOwner();
  const can = useCan();
  const qc = useQueryClient();
  const [releasing, setReleasing] = useState(false);
  const release = useMutation({
    mutationFn: async () => {
      const r = await api.POST("/owner/release");
      if (!r.response.ok) throw new Error(problemOf(r));
    },
    onSuccess: () => {
      setReleasing(false);
      toast.success("Released: this core runs standalone, every setting stays.");
    },
    onError: (e) => toast.error(`Release failed: ${errorMessage(e)}`),
    onSettled: () => void qc.invalidateQueries({ queryKey: ownerKey }),
  });
  const st = q.data;
  const o = st?.owner;
  return (
    <Page>
      <PageHeader title="Owner" description="Whether an EasyManager owns this core, and the code that gives it to one." />
      {q.isPending && <Spinner />}
      {q.error && <ErrorBox error={errorMessage(q.error)} className="mb-4" />}
      {st?.owned && o && (
        <Card className="mb-4">
          <CardHeader
            title={
              <span className="inline-flex items-center gap-2">
                <Router className="size-4 text-accent" /> Managed By EasyManager {o.name}
              </span>
            }
            description="EasyManager owns this core: it alone changes the areas below, with its owner token or a sign-in it opened. Everything else (subscribers, local users, alerts, maintenance, diagnostics) stays yours."
            actions={
              <span className="flex items-center gap-2">
                <OpenManagerButton />
                {can("users.manage") && (
                  <Button variant="danger" size="sm" onClick={() => setReleasing(true)}>
                    <Unlink className="size-3.5" /> Release
                  </Button>
                )}
              </span>
            }
          />
          <Facts
            items={[
              ["Name", <span key="n">{o.name} <span className="text-fg-muted">{o.product} {o.version}</span></span>],
              ["Web URL", managerURL(st) ? <span key="u" className="mono">{managerURL(st)}</span> : "Not Told Yet"],
              ["Addresses", [o.management && `Management ${o.management}`, o.transit && `Transit ${o.transit}`, o.address && `Service ${o.address}`].filter(Boolean).join(", ") || "Not Told Yet"],
              ["Instance", <span key="i" className="mono text-[12px]">{o.instance_id}</span>],
              [
                "Nodes",
                <span key="nodes" className="block space-y-0.5">
                  {o.nodes.map((n) => (
                    <span key={n.url} className="block">
                      {n.name && <span className="mr-1 font-medium">{n.name}</span>}
                      <span className="mono">{n.url}</span>
                      <span className="mono block text-[11.5px] break-all text-fg-muted">{n.fingerprint}</span>
                    </span>
                  ))}
                </span>,
              ],
              ["Calls From", o.caller_addresses.length ? <span key="c" className="mono">{o.caller_addresses.join(", ")}</span> : "Anywhere"],
              ["Claimed", <span key="cl" title={fmtTime(o.claimed_at)}>{fmtRelative(o.claimed_at)} from <span className="mono">{o.claimed_from}</span></span>],
              ["Owner Token", <span key="t"><span className="mono">eo5g_{o.token_prefix}_…</span> <span className="text-fg-muted">(service account {o.account})</span></span>],
              [
                "Owned Areas",
                <span key="ar" className="flex flex-wrap gap-1">
                  {(st.areas ?? []).map((a) => (
                    <Tip key={a} content={OWNED_AREA_TERMS[a as OwnedArea]?.help ?? a}>
                      <Badge tone="accent">{OWNED_AREA_TERMS[a as OwnedArea]?.label ?? a}</Badge>
                    </Tip>
                  ))}
                </span>,
              ],
            ]}
          />
        </Card>
      )}
      {st && !st.owned && (
        <Card className="mb-4">
          <CardHeader
            title={
              <span className="inline-flex items-center gap-2">
                <Router className="size-4 text-fg-muted" /> Standalone
              </span>
            }
            description="No EasyManager owns this core. To give it to one, make an owner code and paste it into EasyManager: it then manages the areas it owns, and every page keeps working from its sign-in."
          />
          {can("users.manage") ? <CodePanel code={st.code} /> : <p className="px-4 pb-3 text-[12.5px] text-fg-muted">Making an owner code needs the users.manage permission.</p>}
        </Card>
      )}
      {st?.owned && (
        <Callout tone="info" title="Releasing">
          Release ends the ownership: the owner's account, token and sign-ins go, the code goes, and every setting stays as it is. It is audited. Make a new code to give the core to an EasyManager again.
        </Callout>
      )}
      <Confirm open={releasing} onOpenChange={setReleasing} title="Release this core from EasyManager?" confirmLabel="Release" danger loading={release.isPending} onConfirm={() => release.mutate()}>
        EasyManager {o?.name} loses its owner token and its sign-ins at once. Every setting stays; this core runs standalone, and its pages become editable here again.
      </Confirm>
    </Page>
  );
}
