// The SIM generator: a range of IMSIs under this core's PLMN with random
// K and OPc (made in the browser with crypto.getRandomValues), as a CSV to
// program blank SIMs with, and optionally added to the core with a
// template's profile.
import { useMemo, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Dices, Download, Plus, RefreshCw } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { Button, Callout, Dialog, Input, Select, Table, Td, Th } from "@/components/ui";
import {
  TEMPLATES,
  deriveOPc,
  download,
  fromTemplate,
  imsiRange,
  msisdnRange,
  randomHex,
  simCsv,
  toInput,
  type SimRow,
} from "@/lib/subscribers";
import { Check, F, useCoreOffer } from "./parts";
import { SuciForSims } from "@/components/suci/SuciForSims";

export function SimGenerator({ onClose, writable }: { onClose: () => void; writable: boolean }) {
  const qc = useQueryClient();
  const offer = useCoreOffer();
  const [plmn, setPlmn] = useState("");
  const [start, setStart] = useState("1");
  const [count, setCount] = useState(10);
  const [msisdn, setMsisdn] = useState("");
  const [amf, setAmf] = useState("8000");
  const [op, setOp] = useState("");
  const [template, setTemplate] = useState("data");
  const [provision, setProvision] = useState(false);
  const [rows, setRows] = useState<SimRow[]>();
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState<{ done: number; added: number; failed: { imsi: string; error: string }[] }>();
  const [error, setError] = useState("");

  const p = plmn || offer.plmn;
  const preview = useMemo(() => {
    try {
      const imsis = imsiRange(p, start, count);
      return { first: imsis[0], last: imsis[imsis.length - 1], err: "" };
    } catch (e) {
      return { first: "", last: "", err: (e as Error).message };
    }
  }, [p, start, count]);
  const width = 15 - p.length;

  const generate = async () => {
    setError("");
    setProgress(undefined);
    try {
      if (!/^[0-9a-fA-F]{4}$/.test(amf)) throw new Error("AMF is 4 hexadecimal characters.");
      if (op && !/^[0-9a-fA-F]{32}$/.test(op)) throw new Error("OP is 32 hexadecimal characters, or empty.");
      const imsis = imsiRange(p, start, count);
      const numbers = msisdnRange(msisdn, count);
      const out: SimRow[] = [];
      for (let i = 0; i < imsis.length; i++) {
        const k = randomHex(16);
        out.push({ imsi: imsis[i], k, opc: op ? await deriveOPc(k, op.toUpperCase()) : randomHex(16), amf: amf.toUpperCase(), msisdn: numbers[i] });
      }
      setRows(out);
    } catch (e) {
      setRows(undefined);
      setError((e as Error).message);
    }
  };

  const save = () => rows && download(`sims-${rows[0].imsi}-${rows.length}.csv`, simCsv(rows));

  const add = async () => {
    if (!rows) return;
    setBusy(true);
    const base = fromTemplate(template, offer.dnns, offer.slices[0] ?? { sst: 1, sd: "" });
    const st = { done: 0, added: 0, failed: [] as { imsi: string; error: string }[] };
    setProgress({ ...st });
    let next = 0;
    const worker = async () => {
      while (next < rows.length) {
        const r = rows[next++];
        const body = toInput({ ...structuredClone(base), imsi: r.imsi, k: r.k, opc: r.opc, amf: r.amf, msisdn: r.msisdn }, true);
        try {
          await unwrap(api.POST("/subscribers", { body }));
          st.added++;
        } catch (e) {
          st.failed.push({ imsi: r.imsi, error: (e as Error).message });
        }
        st.done++;
        setProgress({ ...st, failed: [...st.failed] });
      }
    };
    await Promise.all([worker(), worker(), worker(), worker()]);
    setBusy(false);
    void qc.invalidateQueries({ queryKey: ["subscribers"] });
    void qc.invalidateQueries({ queryKey: ["subscriber-facets"] });
    if (st.failed.length) toast.error(`${st.added} added, ${st.failed.length} failed`);
    else toast.success(`${st.added} subscribers added`);
  };

  const done = progress && progress.done === rows?.length;
  return (
    <Dialog
      open
      onOpenChange={(v) => !v && !busy && onClose()}
      title="Generate SIMs"
      description="A range of IMSIs under this core's PLMN, each with a random K and OPc made in your browser. Download the CSV to program blank SIMs; add them to the core now or import the CSV later."
      wide
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {done ? "Close" : "Cancel"}
          </Button>
          {rows && (
            <Button variant="outline" onClick={save}>
              <Download className="size-4" /> Download CSV
            </Button>
          )}
          {!rows ? (
            <Button variant="primary" disabled={!!preview.err} onClick={() => void generate()}>
              <Dices className="size-4" /> Generate {count > 0 ? count : ""}
            </Button>
          ) : (
            provision &&
            writable &&
            !done && (
              <Button variant="primary" loading={busy} onClick={() => void add()}>
                <Plus className="size-4" /> Add {rows.length} to the core
              </Button>
            )
          )}
        </>
      }
    >
      <div className="space-y-4">
        <div className="grid min-w-0 gap-4 sm:grid-cols-3">
          <F
            label="PLMN"
            help="MCC + MNC: the network part every IMSI starts with. Taken from Core settings so the SIMs are home SIMs of this core."
            hint={offer.plmn ? (plmn && plmn !== offer.plmn ? `Core settings say ${offer.plmn}.` : "From Core settings.") : "Core settings have no PLMN yet."}
          >
            <Input
              className="mono"
              aria-label="PLMN"
              value={p}
              maxLength={6}
              placeholder="00101"
              onChange={(e) => {
                setPlmn(e.target.value.replace(/\D/g, ""));
                setRows(undefined);
              }}
            />
          </F>
          <F label="First MSIN" help={`The SIM number of the first IMSI (up to ${width} digits); the rest count up from it. Zero-padded to 15 digits.`} error={preview.err || undefined} hint={preview.first && `${preview.first} … ${preview.last}`}>
            <Input
              className="mono"
              aria-label="First MSIN"
              value={start}
              inputMode="numeric"
              maxLength={width}
              onChange={(e) => {
                setStart(e.target.value.replace(/\D/g, ""));
                setRows(undefined);
              }}
            />
          </F>
          <F label="How many" help="1 to 1000 at a time." hint="Up to 1000.">
            <Input
              className="mono"
              type="number"
              aria-label="How many"
              min={1}
              max={1000}
              value={count}
              onChange={(e) => {
                setCount(Math.max(0, Math.min(1000, parseInt(e.target.value, 10) || 0)));
                setRows(undefined);
              }}
            />
          </F>
          <F label="First MSISDN" help="Optional: phone numbers counting up from this one, one per SIM. Empty = no numbers (data works without)." hint="Optional.">
            <Input
              className="mono"
              aria-label="First MSISDN"
              value={msisdn}
              inputMode="numeric"
              placeholder="none"
              onChange={(e) => {
                setMsisdn(e.target.value.replace(/\D/g, ""));
                setRows(undefined);
              }}
            />
          </F>
          <F label="AMF" help="Authentication management field, the same for all: 8000 unless the SIM vendor says otherwise.">
            <Input className="mono" aria-label="AMF" value={amf} maxLength={4} onChange={(e) => setAmf(e.target.value.trim())} />
          </F>
          <F
            label="OP (optional)"
            help="If your SIM programmer wants one operator key for all SIMs, give OP: each SIM's OPc is worked out from it and its K. Empty = a random OPc per SIM."
            hint="Empty: random OPc per SIM."
          >
            <Input className="mono" aria-label="OP" value={op} maxLength={32} placeholder="random OPc" onChange={(e) => setOp(e.target.value.trim())} />
          </F>
        </div>
        <SuciForSims />
        {writable && (
          <div className="grid min-w-0 items-end gap-4 sm:grid-cols-[auto_minmax(0,1fr)]">
            <Check checked={provision} onChange={setProvision} className="pb-2">
              Also add them to the core
            </Check>
            <F label="Profile" help="The template the new subscribers get: data networks, QoS and rates. Change them one by one later, or edit the template's result on any SIM and copy its profile.">
              <Select aria-label="Profile" disabled={!provision} value={template} onChange={(e) => setTemplate(e.target.value)}>
                {TEMPLATES.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.title}: {t.description}
                  </option>
                ))}
              </Select>
            </F>
          </div>
        )}
        {error && <Callout tone="err">{error}</Callout>}
        {rows && (
          <div className="min-w-0">
            <div className="mb-1.5 flex items-center gap-2 text-xs text-fg-muted">
              {rows.length} SIM{rows.length === 1 ? "" : "s"} generated. The keys exist only in this window until you download the CSV
              {provision ? " or add them" : ""}.
              <Button size="sm" variant="ghost" className="ml-auto" disabled={busy} onClick={() => void generate()}>
                <RefreshCw className="size-3.5" /> New keys
              </Button>
            </div>
            <div className="max-h-56 overflow-auto rounded-md border border-line">
              <Table>
                <thead>
                  <tr>
                    <Th>IMSI</Th>
                    <Th>K</Th>
                    <Th>OPc</Th>
                    <Th className="hidden sm:table-cell">MSISDN</Th>
                  </tr>
                </thead>
                <tbody>
                  {rows.slice(0, 50).map((r) => (
                    <tr key={r.imsi}>
                      <Td className="mono text-[12px]">{r.imsi}</Td>
                      <Td className="mono text-[11.5px] whitespace-nowrap text-fg-muted">
                        {r.k}
                      </Td>
                      <Td className="mono text-[11.5px] whitespace-nowrap text-fg-muted">
                        {r.opc}
                      </Td>
                      <Td className="mono hidden text-[12px] sm:table-cell">{r.msisdn || "—"}</Td>
                    </tr>
                  ))}
                </tbody>
              </Table>
              {rows.length > 50 && <p className="px-3 py-1.5 text-xs text-fg-subtle">… and {rows.length - 50} more in the CSV.</p>}
            </div>
          </div>
        )}
        {progress && (
          <Callout
            tone={progress.failed.length ? "warn" : done ? "ok" : "info"}
            title={done ? `${progress.added} added${progress.failed.length ? `, ${progress.failed.length} failed` : ""}` : `Adding… ${progress.done} of ${rows?.length}`}
          >
            {progress.failed.length > 0 && (
              <ul className="mt-1 max-h-32 space-y-0.5 overflow-auto text-xs">
                {progress.failed.slice(0, 50).map((x) => (
                  <li key={x.imsi} className="break-words">
                    <span className="mono">{x.imsi}</span>: {x.error}
                  </li>
                ))}
              </ul>
            )}
          </Callout>
        )}
      </div>
    </Dialog>
  );
}
