// "Own EasyDNS": the core's administrator pastes the owner codes EasyDNS
// shows on its first start (one on a single core, EasyDNS A and B on a core
// pair). Each code is parsed at once (POST /easydns/codes/inspect: nothing
// is contacted) and shows the node's address, port and certificate
// fingerprint. Then the addresses (optional here: what is left empty is
// read from the nodes after the claim and confirmed before anything
// changes), then POST /easydns/adopt. The same dialog confirms the
// addresses (POST /easydns/retry with addresses) and takes a new owner code
// (POST /easydns/retry with codes) when the run waits for them.
import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  CheckCircle2,
  KeyRound,
  Link2,
  Play,
  ShieldCheck,
  XCircle,
} from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import {
  addressDraft,
  addressesMissing,
  addressFields,
  codeExplain,
  codeNodes,
  codesBody,
  missingLabel,
  nodeTitle,
  type EasyDNSAddresses,
  type EasyDNSNodeAddress,
} from "@/lib/easydns";
import {
  Button,
  Callout,
  Dialog,
  ErrorBox,
  Field,
  Input,
  Tip,
} from "@/components/ui";

type CodeInfo = Schemas["EasyDNSCodeInfo"];
type Inspect = Schemas["EasyDNSInspectBody"];

/** useEasyDNS is GET /easydns, shared by the card and the dialog. */
export function useEasyDNS(enabled = true) {
  return useQuery({
    queryKey: ["easydns"],
    queryFn: () => unwrap(api.GET("/easydns")),
    refetchInterval: (q) =>
      q.state.data?.running || q.state.data?.state === "releasing"
        ? 2_000
        : 10_000,
    retry: false,
    enabled,
  });
}

export type AdoptMode = "start" | "confirm" | "code";

export function EasyDNSAdoptDialog({
  open,
  onOpenChange,
  mode = "start",
  onPairingLink,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  mode?: AdoptMode;
  /** Shown in start mode: back to the pairing link (EasyDNS adds this core itself). */
  onPairingLink?: () => void;
}) {
  const qc = useQueryClient();
  const st = useEasyDNS(open).data;
  const paired = st?.core_paired ?? false;
  const pair = st?.mode ? st.mode === "pair" : paired;
  const boxes =
    mode === "code"
      ? st?.last_error?.node
        ? [st.last_error.node as "a" | "b"]
        : codeNodes(pair)
      : codeNodes(paired);
  const [codes, setCodes] = useState<Record<string, string>>({});
  const [info, setInfo] = useState<Inspect | null>(null);
  const [addr, setAddr] = useState<EasyDNSAddresses | null>(null);
  const [touched, setTouched] = useState(false);

  useEffect(() => {
    if (!open) {
      setCodes({});
      setInfo(null);
      setAddr(null);
      setTouched(false);
    }
  }, [open]);
  // The confirm form starts from what the run read.
  useEffect(() => {
    if (open && mode === "confirm" && st && !addr) setAddr(addressDraft(st));
  }, [open, mode, st, addr]);

  const inspect = useMutation({
    mutationFn: (c: Record<string, string>) =>
      unwrap(
        api.POST("/easydns/codes/inspect", { body: { codes: codesBody(c) } }),
      ),
    onSuccess: (r) => setInfo(r),
  });
  // Parsed as typed (debounced); the codes go nowhere else.
  const key = JSON.stringify(codesBody(codes));
  useEffect(() => {
    if (!open || mode === "confirm" || key === "{}") {
      setInfo(null);
      return;
    }
    const t = setTimeout(() => inspect.mutate(codes), 250);
    return () => clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, open, mode]);

  const byNode = (n: string): CodeInfo | undefined =>
    info?.codes.find((c) => c.node === n);
  const codesOK = boxes.every((n) => byNode(n)?.valid);
  // The start form's addresses: the codes' addresses as management, the
  // core's zone and upstream router.
  const startDraft = useMemo(() => {
    if (mode !== "start" || !st) return null;
    const d = addressDraft(
      { ...st, nodes: [], mode: paired ? "pair" : "standalone" },
      info?.prefill,
    );
    d.nodes = d.nodes.map((n) => ({
      ...n,
      management: byNode(n.node)?.address ?? "",
    }));
    return d;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode, st, info, paired]);
  const form = mode === "start" ? (touched ? addr : startDraft) : addr;
  const setForm = (a: EasyDNSAddresses) => {
    setTouched(true);
    setAddr(a);
  };

  const done = (what: string) => {
    toast.success(what);
    void qc.invalidateQueries({ queryKey: ["easydns"] });
    onOpenChange(false);
  };
  const adopt = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/easydns/adopt", {
          body: { codes: codesBody(codes), addresses: form ?? undefined },
        }),
      ),
    onSuccess: (r) => done(`Setting up EasyDNS (job ${r.job_id})`),
  });
  const retry = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/easydns/retry", {
          body:
            mode === "confirm"
              ? { addresses: form ?? undefined }
              : { codes: codesBody(codes) },
        }),
      ),
    onSuccess: (r) =>
      done(
        mode === "confirm"
          ? `Addresses confirmed: the setup goes on (job ${r.job_id})`
          : `Claiming again (job ${r.job_id})`,
      ),
  });
  const busy = adopt.isPending || retry.isPending;
  const missing = form ? addressesMissing(form, pair) : [];

  const interfaces: Record<string, string[]> = {};
  for (const n of st?.nodes ?? []) interfaces[n.node] = n.interfaces ?? [];

  const title =
    mode === "confirm"
      ? "Confirm the EasyDNS Addresses"
      : mode === "code"
        ? "New EasyDNS Owner Code"
        : "Own EasyDNS";
  const description =
    mode === "confirm"
      ? "The addresses read from the EasyDNS nodes and this core. Check each one: nothing changes on EasyDNS before you confirm."
      : mode === "code"
        ? "The EasyDNS node must be claimed again. Make a new owner code on it (its first-start page, or easydns owner-code on the node) and paste it here."
        : paired
          ? "This core is a pair, so EasyDNS is a pair too: paste the owner code of each EasyDNS node. The core claims both, sets up their network, forms their pair, adds itself as their source and sets their DNS."
          : "Paste the owner code EasyDNS shows on its first start. The core claims it, sets up its network, adds itself as its source and sets its DNS.";

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      wide
      title={title}
      description={description}
      footer={
        <>
          {mode === "start" && onPairingLink && (
            <Button variant="ghost" onClick={onPairingLink} className="mr-auto">
              <Link2 className="size-3.5" /> Use a Pairing Link Instead
            </Button>
          )}
          <Button variant="ghost" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          {mode === "start" && (
            <Button
              variant="primary"
              disabled={!codesOK}
              loading={adopt.isPending}
              onClick={() => adopt.mutate()}
            >
              <Play className="size-3.5" /> Start
            </Button>
          )}
          {mode === "confirm" && (
            <Button
              variant="primary"
              disabled={missing.length > 0}
              loading={retry.isPending}
              onClick={() => retry.mutate()}
            >
              <CheckCircle2 className="size-3.5" /> Confirm and Go On
            </Button>
          )}
          {mode === "code" && (
            <Button
              variant="primary"
              disabled={!codesOK}
              loading={retry.isPending}
              onClick={() => retry.mutate()}
            >
              <KeyRound className="size-3.5" /> Claim Again
            </Button>
          )}
        </>
      }
    >
      <div className="space-y-5">
        {mode !== "start" && st?.last_error && (
          <Callout tone="warn" title={st.last_error.detail}>
            {codeExplain(st.last_error.code)}
          </Callout>
        )}
        {mode !== "confirm" && (
          <section className="space-y-3">
            <h4 className="label-caps">Owner Codes</h4>
            {boxes.map((n) => (
              <CodeBox
                key={n}
                title={nodeTitle(n, pair || paired)}
                value={codes[n] ?? ""}
                onChange={(v) => setCodes({ ...codes, [n]: v })}
                info={codes[n]?.trim() ? byNode(n) : undefined}
              />
            ))}
            <ErrorBox error={inspect.error} />
            <p className="text-[12px] text-fg-muted">
              A code holds the node's address, port, certificate fingerprint and
              a one-time secret. It is used once, works for a short time, and is
              never stored or logged here.
            </p>
          </section>
        )}
        {form && (mode === "confirm" || codesOK) && (
          <section>
            <h4 className="label-caps mb-1">Addresses</h4>
            <p className="mb-3 text-[12.5px] text-fg-muted">
              {mode === "start"
                ? "Fill in what you know; leave the rest empty. After the claim the core reads each node's network and asks you to confirm before it changes anything."
                : "Every field below is needed. Change what is wrong; the transit interface lists the node's interfaces."}
            </p>
            <AddressForm
              value={form}
              onChange={setForm}
              pair={pair}
              interfaces={interfaces}
              zones={info?.prefill.zones ?? []}
            />
            {mode === "confirm" && missing.length > 0 && (
              <p className="mt-2 text-[12.5px] text-err">
                Missing: {missing.map(missingLabel).join(", ")}
              </p>
            )}
          </section>
        )}
        <ErrorBox error={adopt.error ?? retry.error} />
        {busy && (
          <p className="text-[12.5px] text-fg-muted">Starting the job...</p>
        )}
      </div>
    </Dialog>
  );
}

function CodeBox({
  title,
  value,
  onChange,
  info,
}: {
  title: string;
  value: string;
  onChange: (v: string) => void;
  info?: CodeInfo;
}) {
  return (
    <div className="rounded-md border border-line px-3 py-2.5">
      <Field label={title}>
        <Input
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder="edns-owner1:..."
          className="mono"
          autoComplete="off"
          spellCheck={false}
          aria-label={`${title} owner code`}
        />
      </Field>
      {info &&
        (info.valid ? (
          <dl className="mt-2 grid grid-cols-[max-content_1fr] gap-x-3 gap-y-1 text-[12.5px]">
            <dt className="text-fg-muted">Address:</dt>
            <dd className="mono">{info.address}</dd>
            <dt className="text-fg-muted">Port:</dt>
            <dd className="mono">{info.port}</dd>
            <dt className="flex items-center gap-1 text-fg-muted">
              <ShieldCheck className="size-3.5" /> Fingerprint:
            </dt>
            <dd className="mono break-all">
              <Tip content="sha256 of the node's certificate. The core checks the certificate it is shown against it before it sends the code, so nobody in between can pose as the node.">
                <span>{info.fingerprint}</span>
              </Tip>
            </dd>
          </dl>
        ) : (
          <p className="mt-2 flex items-center gap-1.5 text-[12.5px] text-err">
            <XCircle className="size-3.5" /> {info.error}
          </p>
        ))}
    </div>
  );
}

/** The address form: the pair-wide addresses, then one row per node. */
export function AddressForm({
  value,
  onChange,
  pair,
  interfaces,
  zones,
}: {
  value: EasyDNSAddresses;
  onChange: (a: EasyDNSAddresses) => void;
  pair: boolean;
  interfaces: Record<string, string[]>;
  zones: string[];
}) {
  const set = (k: keyof EasyDNSAddresses, v: string) =>
    onChange({ ...value, [k]: v });
  const setNode = (id: string, k: keyof EasyDNSNodeAddress, v: string) =>
    onChange({
      ...value,
      nodes: value.nodes.map((n) => (n.node === id ? { ...n, [k]: v } : n)),
    });
  const top = ["auth", "recursive", "zone", "upstream_rid"] as const;
  const nodeKeys: (keyof EasyDNSNodeAddress & string)[] = pair
    ? ["transit_interface", "transit", "loopback", "link"]
    : ["transit_interface", "transit", "loopback"];
  return (
    <div className="space-y-4">
      <div className="grid gap-3 md:grid-cols-2">
        {top.map((k) => (
          <Field
            key={k}
            label={addressFields[k].label}
            hint={
              addressFields[k].explain +
              (!pair && (k === "zone" || k === "upstream_rid")
                ? " Optional on a single node."
                : "")
            }
          >
            <Input
              value={value[k] as string}
              onChange={(e) => set(k, e.target.value)}
              className="mono"
              list={k === "zone" ? "easydns-zones" : undefined}
              placeholder={k === "zone" ? zones[0] : undefined}
            />
          </Field>
        ))}
        <datalist id="easydns-zones">
          {zones.map((z) => (
            <option key={z} value={z} />
          ))}
        </datalist>
      </div>
      {value.nodes.map((n) => (
        <div key={n.node} className="rounded-md border border-line px-3 py-2.5">
          <p className="mb-2 text-[13px] font-medium">
            {nodeTitle(n.node, pair)}
            {n.management && (
              <span className="mono ml-2 text-[12px] font-normal text-fg-muted">
                Management: {n.management}
              </span>
            )}
          </p>
          <div
            className={`grid gap-3 ${pair ? "md:grid-cols-4" : "md:grid-cols-3"}`}
          >
            {nodeKeys.map((k) => (
              <Field
                key={k}
                label={addressFields[k].label}
                hint={
                  k === "transit_interface" && n.node === "b"
                    ? "Empty: the same as EasyDNS A's."
                    : undefined
                }
              >
                <Tip content={addressFields[k].explain}>
                  <Input
                    value={n[k]}
                    onChange={(e) => setNode(n.node, k, e.target.value)}
                    className="mono"
                    list={
                      k === "transit_interface"
                        ? `easydns-if-${n.node}`
                        : undefined
                    }
                    placeholder={
                      k === "transit"
                        ? "address/prefix"
                        : k === "transit_interface"
                          ? (interfaces[n.node] ?? [])[0]
                          : undefined
                    }
                  />
                </Tip>
              </Field>
            ))}
            <datalist id={`easydns-if-${n.node}`}>
              {(interfaces[n.node] ?? []).map((i) => (
                <option key={i} value={i} />
              ))}
            </datalist>
          </div>
        </div>
      ))}
    </div>
  );
}
