// The SUCI keys page's dialogs: generate, import, label, retire, delete.
// Every change goes into the core draft; nothing is live until deployed.
import { useEffect, useState } from "react";
import { Callout, Confirm, Dialog, Button, Field, Input, Select, Textarea } from "@/components/ui";
import { PROFILES } from "@/lib/suci";

const draftNote = "The key joins the core draft: Review & deploy loads it in the UDM.";

function SchemePicker({ value, onChange, allowAuto }: { value: number; onChange: (v: number) => void; allowAuto?: boolean }) {
  return (
    <Field
      label="Protection scheme"
      hint={
        value === 0
          ? "Taken from the key: an X25519 key is profile A, a secp256r1 (P-256) key profile B. A raw hex key needs the scheme picked."
          : PROFILES[value].help
      }
    >
      <Select value={value} onChange={(e) => onChange(Number(e.target.value))} aria-label="Protection scheme">
        {allowAuto && <option value={0}>From the key</option>}
        <option value={1}>{PROFILES[1].name}</option>
        <option value={2}>{PROFILES[2].name}</option>
      </Select>
    </Field>
  );
}

function IDField({ value, onChange, next, taken }: { value: string; onChange: (v: string) => void; next: number; taken: number[] }) {
  const n = Number(value);
  const err =
    value === ""
      ? ""
      : !Number.isInteger(n) || n < 1 || n > 254
        ? "1 to 254 (Open5GS's range)."
        : taken.includes(n)
          ? `Key ${n} exists: a key is never replaced, because SIMs may carry it. Pick another ID.`
          : "";
  return (
    <Field
      label="Key ID"
      error={err}
      hint={`The home network public key identifier, 1 to 254: SIMs send it in every SUCI so the UDM picks the right key. Empty: ${next || "none free"}, the lowest free ID.`}
    >
      <Input inputMode="numeric" value={value} placeholder={String(next || "")} onChange={(e) => onChange(e.target.value.replace(/\D/g, ""))} />
    </Field>
  );
}

function LabelField({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return (
    <Field label="Label (optional)" hint="Your note, for example the SIM batch programmed with this key.">
      <Input value={value} maxLength={80} onChange={(e) => onChange(e.target.value)} />
    </Field>
  );
}

export function GenerateDialog({
  open,
  onOpenChange,
  next,
  taken,
  busy,
  error,
  onGenerate,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  next: number;
  taken: number[];
  busy: boolean;
  error?: React.ReactNode;
  onGenerate: (b: { scheme: number; id?: number; label?: string }) => void;
}) {
  const [scheme, setScheme] = useState(2);
  const [id, setId] = useState("");
  const [label, setLabel] = useState("");
  useEffect(() => {
    if (open) {
      setId("");
      setLabel("");
    }
  }, [open]);
  const bad = id !== "" && (Number(id) < 1 || Number(id) > 254 || taken.includes(Number(id)));
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title="Generate a key"
      description="A new key pair, made on this host. The private key goes straight to the encrypted secret store; only the public key is shown."
      footer={
        <>
          <span className="mr-auto text-xs text-fg-muted">{draftNote}</span>
          <Button onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button variant="primary" loading={busy} disabled={bad} onClick={() => onGenerate({ scheme, id: id ? Number(id) : undefined, label: label || undefined })}>
            Generate
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <SchemePicker value={scheme} onChange={setScheme} />
        <IDField value={id} onChange={setId} next={next} taken={taken} />
        <LabelField value={label} onChange={setLabel} />
        <p className="text-xs text-fg-muted">
          Rotating keys means adding one with a new ID: SIMs programmed with the old key keep working until you retire it.
        </p>
        {error}
      </div>
    </Dialog>
  );
}

export function ImportDialog({
  open,
  onOpenChange,
  next,
  taken,
  busy,
  error,
  onImport,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  next: number;
  taken: number[];
  busy: boolean;
  error?: React.ReactNode;
  onImport: (b: { scheme?: number; id?: number; label?: string; private_key: string }) => void;
}) {
  const [scheme, setScheme] = useState(0);
  const [id, setId] = useState("");
  const [label, setLabel] = useState("");
  const [key, setKey] = useState("");
  useEffect(() => {
    if (open) {
      setId("");
      setLabel("");
      setKey("");
    }
  }, [open]);
  const hex = key.trim() !== "" && !key.includes("-----BEGIN");
  const bad = key.trim() === "" || (hex && scheme === 0) || (id !== "" && (Number(id) < 1 || Number(id) > 254 || taken.includes(Number(id))));
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      wide
      title="Import a key"
      description="For SIMs already programmed with a key made elsewhere: give the UDM its private key, under the key ID those SIMs carry."
      footer={
        <>
          <span className="mr-auto text-xs text-fg-muted">{draftNote}</span>
          <Button onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button
            variant="primary"
            loading={busy}
            disabled={bad}
            onClick={() => onImport({ scheme: scheme || undefined, id: id ? Number(id) : undefined, label: label || undefined, private_key: key })}
          >
            Import
          </Button>
        </>
      }
    >
      <div className="grid gap-3 md:grid-cols-2">
        <div className="md:col-span-2">
          <Field
            label="Private key"
            hint="PEM (BEGIN PRIVATE KEY, or BEGIN EC PRIVATE KEY for profile B; unencrypted), or the 32-byte key as 64 hex digits. It is checked against what the UDM loads, stored encrypted and never shown again. The Open5GS sample keys and the 3GPP test keys are refused: their private keys are public."
          >
            <Textarea
              rows={7}
              className="font-mono text-xs"
              value={key}
              spellCheck={false}
              autoComplete="off"
              placeholder={"-----BEGIN PRIVATE KEY-----\n…\n-----END PRIVATE KEY-----"}
              onChange={(e) => setKey(e.target.value)}
            />
          </Field>
        </div>
        <SchemePicker value={scheme} onChange={setScheme} allowAuto />
        <IDField value={id} onChange={setId} next={next} taken={taken} />
        <div className="md:col-span-2">
          <LabelField value={label} onChange={setLabel} />
        </div>
        {hex && scheme === 0 && (
          <div className="md:col-span-2">
            <Callout tone="info">A raw hex key doesn't say its curve: pick the protection scheme.</Callout>
          </div>
        )}
        {error && <div className="md:col-span-2">{error}</div>}
      </div>
    </Dialog>
  );
}

export function LabelDialog({
  open,
  onOpenChange,
  id,
  current,
  busy,
  onSave,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  id: number;
  current: string;
  busy: boolean;
  onSave: (label: string) => void;
}) {
  const [label, setLabel] = useState(current);
  useEffect(() => {
    if (open) setLabel(current);
  }, [open, current]);
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={`Label key ${id}`}
      footer={
        <>
          <Button onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button variant="primary" loading={busy} onClick={() => onSave(label)}>
            Save
          </Button>
        </>
      }
    >
      <LabelField value={label} onChange={setLabel} />
    </Dialog>
  );
}

export function RetireConfirm({ open, onOpenChange, id, busy, onConfirm }: { open: boolean; onOpenChange: (v: boolean) => void; id: number; busy: boolean; onConfirm: () => void }) {
  return (
    <Confirm open={open} onOpenChange={onOpenChange} title={`Retire key ${id}?`} confirmLabel="Retire" danger loading={busy} onConfirm={onConfirm}>
      <p>
        Once deployed, the UDM stops loading key {id}. SIMs that still conceal their identity with it can no longer register on 5G until they
        are reprogrammed with another key (4G is not affected).
      </p>
      <p className="mt-2 text-fg-muted">
        Retire a key once its SIMs have moved to a newer one. The private key is kept: Reinstate brings it back, and Delete removes it for good.
      </p>
    </Confirm>
  );
}

export function DeleteConfirm({ open, onOpenChange, id, busy, onConfirm }: { open: boolean; onOpenChange: (v: boolean) => void; id: number; busy: boolean; onConfirm: () => void }) {
  const [typed, setTyped] = useState("");
  useEffect(() => {
    if (open) setTyped("");
  }, [open]);
  const want = `delete key ${id}`;
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={`Delete key ${id} for good?`}
      footer={
        <>
          <Button onClick={() => onOpenChange(false)}>Cancel</Button>
          <Button variant="danger" loading={busy} disabled={typed.trim() !== want} onClick={onConfirm}>
            Delete
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3 text-sm">
        <p>
          The next deployment removes the key file and the stored private key. There is no undo, and no backup or rollback brings it back: SIMs
          programmed with key {id} can never use it again.
        </p>
        <Field label={`Type "${want}" to confirm`}>
          <Input value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" />
        </Field>
      </div>
    </Dialog>
  );
}
