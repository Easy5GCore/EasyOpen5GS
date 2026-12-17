// One SUCI home-network key: profile, status, every public-key format with
// copy buttons, the scheme/key-ID pair SIMs are programmed with, and the
// key's actions (label, retire, reinstate, delete, SIM data).
import { useState } from "react";
import { Ban, FileJson, Pencil, RotateCcw, Trash2 } from "lucide-react";
import type { Schemas } from "@/lib/api";
import { cn, fmtRelative } from "@/lib/utils";
import { STATUS, hexCase, keyActions, profileOf, type KeyStatus } from "@/lib/suci";
import { Badge, Button, Card, Tip } from "@/components/ui";
import { CopyButton } from "@/components/apidocs/common";
import { Help } from "@/components/core/parts";

export type SUCIKey = Schemas["CoreSUCIKeyView"];

/** KeyValue is one labelled value with its explanation and a copy button. */
export function KeyValue({ label, help, value, copy, mono = true }: { label: string; help: React.ReactNode; value: React.ReactNode; copy?: string; mono?: boolean }) {
  copy ??= typeof value === "string" ? value : undefined;
  return (
    <div className="grid gap-1 sm:grid-cols-[11rem_1fr] sm:gap-3">
      <div className="flex items-center gap-1 text-xs font-medium text-fg-muted">
        {label} <Help>{help}</Help>
      </div>
      <div className="flex min-w-0 items-start gap-1">
        <div className={cn("min-w-0 flex-1 text-[13px] break-all text-fg", mono && "font-mono")}>{value}</div>
        {copy && <CopyButton text={copy} className="shrink-0" />}
      </div>
    </div>
  );
}

export function KeyCard({
  k,
  keys,
  has5G,
  writable,
  busy,
  onRetire,
  onReinstate,
  onDelete,
  onLabel,
  onSimData,
}: {
  k: SUCIKey;
  keys: SUCIKey[];
  has5G: boolean;
  writable: boolean;
  busy: boolean;
  onRetire: () => void;
  onReinstate: () => void;
  onDelete: () => void;
  onLabel: () => void;
  onSimData: () => void;
}) {
  const [upper, setUpper] = useState(false);
  const [pem, setPem] = useState(false);
  const p = profileOf(k.scheme);
  const st = STATUS[k.status as KeyStatus] ?? STATUS.retired;
  const can = keyActions(k, keys, has5G);
  return (
    <Card className={cn(k.retired && "opacity-90")}>
      <div className="flex flex-wrap items-start justify-between gap-3 border-b border-line px-4 py-2.5">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-sm font-semibold text-fg tabular-nums">Key {k.id}</h3>
            <Tip content={p.help}>
              <span className="cursor-help">
                <Badge tone={k.scheme === 2 ? "accent" : "info"}>Profile {p.letter}</Badge>
              </span>
            </Tip>
            <Tip content={st.help}>
              <span className="cursor-help">
                <Badge tone={st.tone}>{st.label}</Badge>
              </span>
            </Tip>
            {k.published && (
              <Tip content="Its private key is public: anyone can reveal the identity of SIMs using it. Retire it.">
                <span className="cursor-help">
                  <Badge tone="err">published sample key</Badge>
                </span>
              </Tip>
            )}
            {!k.stored && (
              <Tip content="Its private key is not in the secret store: it can't be written or loaded again.">
                <span className="cursor-help">
                  <Badge tone="err">private key missing</Badge>
                </span>
              </Tip>
            )}
          </div>
          <p className="mt-0.5 text-xs text-fg-muted">
            {k.label ? <span className="text-fg">{k.label} · </span> : null}
            {k.source === "imported" ? "Imported" : "Generated"} {fmtRelative(k.created)} · {p.curve} ·{" "}
            <Tip content="A short identifier of the public key (first 8 bytes of its SHA-256): compare it with what the SIM vendor reports.">
              <span className="cursor-help font-mono">{k.fingerprint}</span>
            </Tip>
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Button size="sm" variant="ghost" onClick={onSimData} title="What to program into SIMs for this key">
            <FileJson className="size-3.5" /> SIM data
          </Button>
          {writable && can.label && (
            <Button size="sm" variant="ghost" onClick={onLabel} disabled={busy} title="Change the label">
              <Pencil className="size-3.5" /> Label
            </Button>
          )}
          {writable && !k.retired && (
            <Button size="sm" variant="outline" onClick={onRetire} disabled={busy || !can.retire} title={can.retireWhyNot || "Stop loading this key in the UDM"}>
              <Ban className="size-3.5" /> Retire
            </Button>
          )}
          {writable && k.retired && k.status !== "deleting" && (
            <Button size="sm" variant="outline" onClick={onReinstate} disabled={busy || !can.reinstate} title="Load this key in the UDM again">
              <RotateCcw className="size-3.5" /> Reinstate
            </Button>
          )}
          {writable && k.retired && k.status !== "deleting" && (
            <Button size="sm" variant="ghost" onClick={onDelete} disabled={busy || !can.delete} title={can.deleteWhyNot || "Delete this key for good"}>
              <Trash2 className="size-3.5 text-err" /> Delete
            </Button>
          )}
        </div>
      </div>
      <div className="flex flex-col gap-2.5 px-4 py-3">
        <KeyValue
          label="Program SIMs with"
          mono={false}
          copy={`protection scheme ${k.scheme}, home network public key ID ${k.id}`}
          help="The pair a SIM is personalised with: the protection scheme identifier (1 = profile A, 2 = profile B; 0 would be the null scheme, no concealment) and the home network public key identifier, which the phone sends in every SUCI so the UDM knows which key to use."
          value={
            <span>
              Protection scheme <b className="font-mono">{k.scheme}</b> ({p.name}) · key ID <b className="font-mono">{k.id}</b>
            </span>
          }
        />
        <KeyValue
          label={k.scheme === 2 ? "Public key (compressed)" : "Public key"}
          copy={hexCase(k.public_key, upper)}
          help={
            k.scheme === 2
              ? "The home network public key as SIM tools and UERANSIM take it: the compressed secp256r1 point, 02 or 03 followed by X (33 bytes, 66 hex digits), as in TS 33.501 Annex C.3.4.2 and pySim's EF.SUCI_Calc_Info."
              : "The home network public key: the 32-byte X25519 key (64 hex digits). X25519 has no compressed form."
          }
          value={
            <span>
              {hexCase(k.public_key, upper)}{" "}
              <button type="button" className="ml-1 text-[11px] text-accent hover:underline" onClick={() => setUpper((u) => !u)}>
                {upper ? "lower case" : "UPPER CASE"}
              </button>
            </span>
          }
        />
        {k.public_key_uncompressed && (
          <KeyValue
            label="Public key (uncompressed)"
            copy={hexCase(k.public_key_uncompressed, upper)}
            help="The same profile B key as the uncompressed point: 04 followed by X and Y (65 bytes, 130 hex digits). Some SIM tools ask for this form."
            value={hexCase(k.public_key_uncompressed, upper)}
          />
        )}
        <KeyValue
          label="Public key (PEM)"
          copy={k.public_key_pem}
          help="The public key as a PEM block (SubjectPublicKeyInfo), for tools that read key files (openssl pkey -pubin -in key.pem -text)."
          value={
            pem ? (
              <pre className="text-[12px] whitespace-pre-wrap">{k.public_key_pem}</pre>
            ) : (
              <button type="button" className="text-[12px] text-accent hover:underline" onClick={() => setPem(true)}>
                Show PEM
              </button>
            )
          }
        />
        <KeyValue
          label="Key file"
          copy={k.path}
          help="Where the UDM reads the private key (0600, owner open5gs). The private key never leaves this host through EasyOpen5GS: it is kept encrypted in the secret store and written here by a deployment."
          value={<span className="text-fg-muted">{k.path}</span>}
        />
      </div>
    </Card>
  );
}
