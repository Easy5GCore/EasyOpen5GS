// "Pair with EasyIMS" or "Pair with EasyDNS": the core's administrator
// chooses the peer and what its link may do, mints a one-time pairing link
// (POST /link/pairing-codes), copies it to the peer, and can revoke it
// (DELETE /link/pairing-codes?kind=). The dialog watches GET /link?kind= and
// says when the peer has used the link. Choosing EasyDNS opens the
// owner-code dialog first (the core sets EasyDNS up and owns it); its
// pairing link stays one click away.
import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Ban, CheckCircle2, Link2, ShieldCheck, Timer } from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import {
  autoApplyOptions,
  dnsScopes,
  linkScopes,
  parsePairingLink,
  peerKinds,
  remaining,
  type PeerKind,
} from "@/lib/link";
import { fmtTime } from "@/lib/utils";
import {
  Badge,
  Button,
  Callout,
  Dialog,
  ErrorBox,
  Field,
  Input,
  Segmented,
  Switch,
  Tip,
} from "@/components/ui";
import { CopyButton, useLink } from "./parts";
import { EasyDNSAdoptDialog } from "./EasyDNSAdoptDialog";

type Policy = Schemas["LinkPolicy"];
type Minted = Schemas["LinkMinted"];

/** What each peer kind's pairing says, where the two differ. */
const peerText: Record<
  PeerKind,
  {
    description: string;
    paired: string;
    steps: string[];
  }
> = {
  easyims: {
    description:
      "Make a one-time pairing link here and paste it on EasyIMS's Packet core page. EasyIMS then sends its IMS settings; nothing changes on this core until they are reviewed and applied.",
    paired:
      "The link is made. EasyIMS now shows its review: the core's plan and its own. Changes it applies appear on this page.",
    steps: [
      "Open Packet core and choose EasyOpen5GS (linked).",
      "Paste this link. EasyIMS checks the pin, pairs, and sends its IMS settings.",
    ],
  },
  easydns: {
    description:
      "Make a one-time pairing link here and paste it on EasyDNS. EasyDNS then reads this core's DNS manifest (its zones, records and DNS clients) and serves them; it changes nothing on this core.",
    paired:
      "The link is made. EasyDNS now reads this core's DNS manifest and follows each deployment. Its status shows in the EasyDNS link card on this page.",
    steps: [
      "Add this core as a source on EasyDNS.",
      "Paste this link. EasyDNS checks the pin, pairs, and reads this core's DNS manifest (GET /link/dns).",
      "EasyDNS shows the records it serves and where each comes from. Nothing changes on this core.",
    ],
  },
};

export function PairDialog({
  open,
  onOpenChange,
  kind = "easyims",
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  /** The peer the dialog starts with; the administrator can change it. */
  kind?: PeerKind;
}) {
  const qc = useQueryClient();
  const [peer, setPeer] = useState<PeerKind>(kind);
  const ims = peer === "easyims";
  const name = peerKinds[peer].title;
  const text = peerText[peer];
  const link = useLink(peer);
  const [scopes, setScopes] = useState<string[]>(
    linkScopes.filter((s) => s.default).map((s) => s.id),
  );
  const [policy, setPolicy] = useState<Policy>({
    auto_apply: "brief",
    require_core_approval: false,
    share_metrics: true,
  });
  const [ttl, setTTL] = useState(15);
  const [host, setHost] = useState("");
  const [minted, setMinted] = useState<Minted | null>(null);
  const [now, setNow] = useState(Date.now());
  // EasyDNS: owner codes (the core owns it) or the pairing link.
  const [byLink, setByLink] = useState(false);

  useEffect(() => {
    if (open) {
      setPeer(kind);
      setByLink(false);
    }
  }, [open, kind]);

  useEffect(() => {
    if (!minted) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [minted]);

  const mint = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/link/pairing-codes", {
          body: {
            peer_kind: peer,
            scopes: ims ? scopes : dnsScopes.map((s) => s.id),
            policy: ims ? policy : undefined,
            ttl_minutes: ttl,
            host: host.trim() || undefined,
          },
        }),
      ),
    onSuccess: (m) => {
      setMinted(m);
      setNow(Date.now());
      void qc.invalidateQueries({ queryKey: ["link"] });
    },
  });
  const revoke = useMutation({
    mutationFn: () =>
      unwrap(
        api.DELETE("/link/pairing-codes", {
          params: { query: { kind: peer } },
        }),
      ),
    onSuccess: (r) => {
      toast.success(
        r.revoked
          ? "The pairing link no longer works"
          : "No pairing link was open",
      );
      setMinted(null);
      void qc.invalidateQueries({ queryKey: ["link"] });
    },
  });

  const close = (v: boolean) => {
    if (!v) {
      setMinted(null);
      mint.reset();
      revoke.reset();
    }
    onOpenChange(v);
  };

  const left = remaining(minted?.expires_at, now);
  const parts = minted ? parsePairingLink(minted.pairing_link) : null;
  const pairedPeer =
    minted &&
    link.data?.peer &&
    link.data.state !== "unlinked" &&
    link.data.state !== "pairing"
      ? link.data.peer
      : null;

  if (peer === "easydns" && !byLink && !minted) {
    return (
      <EasyDNSAdoptDialog
        open={open}
        onOpenChange={close}
        onPairingLink={() => setByLink(true)}
      />
    );
  }

  return (
    <Dialog
      open={open}
      onOpenChange={close}
      wide
      title={`Pair with ${name}`}
      description={text.description}
      footer={
        minted ? (
          <>
            {!pairedPeer && (
              <Button
                variant="ghost"
                onClick={() => revoke.mutate()}
                loading={revoke.isPending}
              >
                <Ban className="size-3.5" /> Revoke this link
              </Button>
            )}
            <Button variant="primary" onClick={() => close(false)}>
              Done
            </Button>
          </>
        ) : (
          <>
            <Button variant="ghost" onClick={() => close(false)}>
              Cancel
            </Button>
            <Button
              variant="primary"
              onClick={() => mint.mutate()}
              loading={mint.isPending}
            >
              <Link2 className="size-3.5" /> Make the pairing link
            </Button>
          </>
        )
      }
    >
      {!minted ? (
        <div className="space-y-5">
          <section>
            <h4 className="label-caps mb-1">Pair with</h4>
            <div className="flex flex-wrap items-center gap-3">
              <Segmented
                value={peer}
                onChange={(v) => {
                  setPeer(v);
                  mint.reset();
                }}
                options={(Object.keys(peerKinds) as PeerKind[]).map((k) => ({
                  value: k,
                  label: peerKinds[k].title,
                  title: peerKinds[k].explain,
                }))}
              />
              <span className="text-[12.5px] text-fg-muted">
                {peerKinds[peer].explain} One link of each kind at a time.
              </span>
              {!ims && (
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => setByLink(false)}
                >
                  Own EasyDNS With Its Owner Codes Instead
                </Button>
              )}
            </div>
          </section>
          {ims ? (
            <>
              <section>
                <h4 className="label-caps mb-1">What EasyIMS may do</h4>
                <p className="mb-2 text-[12.5px] text-fg-muted">
                  The link always lets EasyIMS read this core's manifest (its
                  names, addresses and data networks), send its IMS settings and
                  report its status. These scopes add to that; the link's token
                  gets exactly these and works only from the address EasyIMS
                  pairs from.
                </p>
                <div className="space-y-1.5">
                  {linkScopes.map((s) => (
                    <label
                      key={s.id}
                      className="flex cursor-pointer items-start gap-2.5 rounded-md border border-line px-3 py-2 hover:bg-surface-2"
                    >
                      <input
                        type="checkbox"
                        className="mt-0.5"
                        checked={scopes.includes(s.id)}
                        onChange={(e) =>
                          setScopes(
                            e.target.checked
                              ? [...scopes, s.id]
                              : scopes.filter((x) => x !== s.id),
                          )
                        }
                      />
                      <span>
                        <span className="text-[13px] font-medium">
                          {s.title}
                        </span>{" "}
                        <span className="mono text-[11.5px] text-fg-subtle">
                          {s.id}
                        </span>
                        <span className="block text-[12px] text-fg-muted">
                          {s.explain}
                        </span>
                      </span>
                    </label>
                  ))}
                </div>
              </section>
              <section>
                <h4 className="label-caps mb-1">
                  What EasyIMS may apply without a person
                </h4>
                <p className="mb-2 text-[12.5px] text-fg-muted">
                  Every change EasyIMS asks for has an impact class. Up to the
                  level you pick, EasyIMS's sync applies it on its own; above
                  it, a person on EasyIMS must accept it. Disruptive changes (an
                  SMF, MME or HSS restart drops sessions) always need a person.
                </p>
                <div className="grid gap-1.5 md:grid-cols-3">
                  {autoApplyOptions.map((o) => (
                    <label
                      key={o.value}
                      className="flex cursor-pointer items-start gap-2 rounded-md border border-line px-3 py-2 hover:bg-surface-2"
                    >
                      <input
                        type="radio"
                        name="auto_apply"
                        className="mt-0.5"
                        checked={policy.auto_apply === o.value}
                        onChange={() =>
                          setPolicy({ ...policy, auto_apply: o.value })
                        }
                      />
                      <span>
                        <span className="text-[13px] font-medium">
                          {o.title}
                        </span>
                        <span className="block text-[12px] text-fg-muted">
                          {o.explain}
                        </span>
                      </span>
                    </label>
                  ))}
                </div>
                <div className="mt-3 space-y-2.5">
                  <label className="flex items-start gap-2.5">
                    <Switch
                      checked={policy.require_core_approval}
                      onCheckedChange={(v) =>
                        setPolicy({ ...policy, require_core_approval: v })
                      }
                      label="Ask me first"
                    />
                    <span>
                      <span className="text-[13px] font-medium">
                        Ask me first
                      </span>
                      <span className="block text-[12px] text-fg-muted">
                        Every change EasyIMS applies waits here as "waits for
                        you" until a core administrator approves it on this
                        page. Changes that touch this core's management address
                        or transit always wait, whatever you choose.
                      </span>
                    </span>
                  </label>
                  <label className="flex items-start gap-2.5">
                    <Switch
                      checked={policy.share_metrics}
                      onCheckedChange={(v) =>
                        setPolicy({ ...policy, share_metrics: v })
                      }
                      label="Share metrics"
                    />
                    <span>
                      <span className="text-[13px] font-medium">
                        Share metrics
                      </span>
                      <span className="block text-[12px] text-fg-muted">
                        Let EasyIMS scrape the MME, AMF, SMF, UPF and PCF
                        Prometheus metrics (open to EasyIMS's addresses only)
                        for its dashboards. Off: they are never shared, whatever
                        EasyIMS asks.
                      </span>
                    </span>
                  </label>
                </div>
              </section>
            </>
          ) : (
            <section>
              <h4 className="label-caps mb-1">What EasyDNS may do</h4>
              <p className="mb-2 text-[12.5px] text-fg-muted">
                EasyDNS only reads. The link lets it report its status (the
                heartbeat), read this core's manifest and this grant; nothing
                else, and only from the address EasyDNS pairs from. There is
                nothing to apply, so there is no policy to choose.
              </p>
              <div className="space-y-1.5">
                {dnsScopes.map((s) => (
                  <div
                    key={s.id}
                    className="flex items-start gap-2.5 rounded-md border border-line px-3 py-2"
                  >
                    <input
                      type="checkbox"
                      className="mt-0.5"
                      checked
                      disabled
                      aria-label={s.title}
                    />
                    <span>
                      <span className="text-[13px] font-medium">{s.title}</span>{" "}
                      <span className="mono text-[11.5px] text-fg-subtle">
                        {s.id}
                      </span>
                      <span className="block text-[12px] text-fg-muted">
                        {s.explain}
                      </span>
                    </span>
                  </div>
                ))}
              </div>
            </section>
          )}
          <div className="grid gap-4 md:grid-cols-2">
            <Field
              label="Valid for (minutes)"
              hint="1 to 60. The link works once; an unused link stops working after this."
            >
              <Input
                type="number"
                min={1}
                max={60}
                value={ttl}
                onChange={(e) =>
                  setTTL(
                    Math.min(60, Math.max(1, Number(e.target.value) || 15)),
                  )
                }
              />
            </Field>
            <Field
              label={`Address ${name} reaches this core at`}
              hint={`host or host:port in the link. Empty: the address this browser uses (${location.host}). Use a name or address ${name} can reach.`}
            >
              <Input
                value={host}
                onChange={(e) => setHost(e.target.value)}
                placeholder={location.host}
                className="mono"
              />
            </Field>
          </div>
          <ErrorBox error={mint.error} />
        </div>
      ) : (
        <div className="space-y-4">
          {pairedPeer ? (
            <Callout tone="ok" title={`${name} paired: ${pairedPeer.name}`}>
              {text.paired}
            </Callout>
          ) : left.expired ? (
            <Callout tone="warn" title="This pairing link expired">
              Make a new one: close this dialog and choose Pair with {name}{" "}
              again.
            </Callout>
          ) : (
            <Callout tone="info" title="Shown once">
              Copy the link now: the code is stored only as a hash, so this
              dialog is the only place it appears. Lost it? Revoke it and make a
              new one.
            </Callout>
          )}
          <div>
            <div className="mb-1 flex items-center justify-between gap-2">
              <h4 className="label-caps">Pairing link</h4>
              <div className="flex items-center gap-2">
                <Tip
                  content={`Valid until ${fmtTime(minted.expires_at)}. After that, or once used, it stops working.`}
                >
                  <Badge
                    tone={
                      left.expired
                        ? "err"
                        : left.seconds < 120
                          ? "warn"
                          : "info"
                    }
                  >
                    <Timer className="size-3" />{" "}
                    {left.expired ? "expired" : `${left.text} left`}
                  </Badge>
                </Tip>
                <CopyButton
                  text={minted.pairing_link}
                  label="Copy link"
                  what="Pairing link copied"
                />
              </div>
            </div>
            <div
              className="mono rounded-md border border-line bg-surface-2 px-3 py-2 text-[12.5px] break-all select-all"
              data-testid="pairing-link"
            >
              {minted.pairing_link}
            </div>
          </div>
          {parts && (
            <dl className="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-2 text-[13px]">
              <dt className="text-fg-muted">Address</dt>
              <dd>
                <span className="mono">{parts.host}</span>
                <span className="block text-[12px] text-fg-muted">
                  Where {name} connects (HTTPS, this web UI's port).
                </span>
              </dd>
              <dt className="text-fg-muted">Code</dt>
              <dd>
                <span className="mono">{parts.code}</span>
                <span className="block text-[12px] text-fg-muted">
                  24 characters, 120 random bits, single use. Five wrong
                  attempts from anywhere close every open link.
                </span>
              </dd>
              <dt className="flex items-start gap-1 text-fg-muted">
                <ShieldCheck className="mt-0.5 size-3.5" /> Pin
              </dt>
              <dd>
                <span className="mono break-all">{parts.pin}</span>
                <span className="block text-[12px] text-fg-muted">
                  {parts.pin.startsWith("spki-")
                    ? `The fingerprint of the web certificate's public key (a certificate from a public CA is installed). ${name} checks the key it is shown against it before it sends the code. If that key changes, pair again.`
                    : `sha256 of this appliance's own certificate authority (the CA that issues and renews the web certificate). Before it sends the code, ${name} checks that the certificate it is shown comes from exactly this CA and names this address; from then on it trusts only this CA for this core, so nobody in between can pose as it.`}
                </span>
              </dd>
              <dt className="text-fg-muted">Grants</dt>
              <dd className="flex flex-wrap gap-1">
                {minted.scopes.map((s) => (
                  <Badge key={s} tone="neutral" className="mono">
                    {s}
                  </Badge>
                ))}
              </dd>
            </dl>
          )}
          <div className="rounded-md border border-line px-3 py-2.5 text-[13px]">
            <p className="mb-1 font-medium">On {name}</p>
            <ol className="list-decimal space-y-0.5 pl-5 text-fg-muted">
              {text.steps.map((s) => (
                <li key={s}>{s}</li>
              ))}
              {ims && (
                <li>
                  Review the plan there. Disruptive steps (an SMF restart) need
                  your acceptance there
                  {policy.require_core_approval
                    ? ", then your approval here"
                    : ""}
                  .
                </li>
              )}
            </ol>
            {pairedPeer && (
              <p className="mt-2 flex items-center gap-1.5 text-ok">
                <CheckCircle2 className="size-4" /> Paired with{" "}
                {pairedPeer.name}{" "}
                {pairedPeer.version && `(${name} ${pairedPeer.version})`}
              </p>
            )}
          </div>
          <ErrorBox error={revoke.error} />
        </div>
      )}
    </Dialog>
  );
}
