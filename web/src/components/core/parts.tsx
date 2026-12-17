import { useState, type ReactNode } from "react";
import { ChevronDown, ChevronRight, CircleHelp } from "lucide-react";
import { cn } from "@/lib/utils";
import { listText, parseList } from "@/lib/listfield";
import { TERMS, type Term } from "@/lib/core";
import type { CoreProblem as Problem } from "@/lib/api";
import { Badge, Card, Input, Tip } from "@/components/ui";

// Building blocks of the core setup wizard, in the EasyIMS vocabulary:
// choice tiles (the Charging page's mode tiles, larger), a folding section
// for advanced settings, explained interface names and list inputs.

/** ChoiceTile is one option of a radio group drawn as a card. */
export function ChoiceTile({
  name,
  checked,
  onSelect,
  icon,
  title,
  text,
  footer,
  disabled,
}: {
  name: string;
  checked: boolean;
  onSelect: () => void;
  icon?: ReactNode;
  title: string;
  text: ReactNode;
  footer?: ReactNode;
  disabled?: boolean;
}) {
  return (
    <label
      className={cn(
        "flex cursor-pointer items-start gap-3 rounded-lg border px-4 py-3 text-sm transition-colors",
        checked
          ? "border-accent/50 bg-accent-soft"
          : "border-line bg-surface hover:bg-surface-2",
        disabled && "cursor-not-allowed opacity-60",
      )}
    >
      <input
        type="radio"
        name={name}
        className="mt-2 accent-[var(--color-accent)]"
        checked={checked}
        disabled={disabled}
        onChange={onSelect}
      />
      <span className="min-w-0 flex-1">
        <span className="flex items-center gap-2 font-semibold text-fg">
          {icon && (
            <span
              className={cn(
                "grid h-7 min-w-7 shrink-0 place-items-center rounded-md px-1 [&>svg]:size-4",
                checked ? "bg-accent text-accent-fg" : "bg-surface-3 text-fg-muted",
              )}
              aria-hidden
            >
              {icon}
            </span>
          )}
          {title}
        </span>
        <span className="mt-1 block text-[12.5px] leading-5 text-fg-muted">
          {text}
        </span>
        {footer && <span className="mt-2 block">{footer}</span>}
      </span>
    </label>
  );
}

/** Section is a card whose body folds away (the advanced settings). */
export function Section({
  title,
  description,
  defaultOpen = false,
  children,
}: {
  title: string;
  description?: string;
  defaultOpen?: boolean;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(defaultOpen);
  // Not a <button>: the read-only fieldset disables buttons, and a
  // read-only user may still unfold a section to read it.
  return (
    <Card>
      <div
        role="button"
        tabIndex={0}
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            setOpen((o) => !o);
          }
        }}
        className={cn(
          "flex w-full cursor-pointer items-start gap-2 px-4 py-2.5 text-left select-none hover:bg-surface-2/60",
          open && "border-b border-line",
        )}
      >
        {open ? (
          <ChevronDown className="mt-0.5 size-4 shrink-0 text-fg-subtle" />
        ) : (
          <ChevronRight className="mt-0.5 size-4 shrink-0 text-fg-subtle" />
        )}
        <span className="min-w-0">
          <span className="block text-sm font-semibold text-fg">{title}</span>
          {description && (
            <span className="mt-0.5 block text-xs text-fg-muted">
              {description}
            </span>
          )}
        </span>
      </div>
      {open && children}
    </Card>
  );
}

/** TermBadge is an interface name (S1-MME, SBI …) whose tooltip explains it. */
export function TermBadge({
  term,
  tone = "neutral",
}: {
  term: string | Term;
  tone?: "neutral" | "accent" | "info";
}) {
  const t = typeof term === "string" ? (TERMS[term] ?? { label: term, help: term }) : term;
  return (
    <Tip content={t.help}>
      <span className="cursor-help">
        <Badge tone={tone}>{t.label}</Badge>
      </span>
    </Tip>
  );
}

/** Help is a question-mark icon with an explanation on hover. */
export function Help({ children }: { children: ReactNode }) {
  return (
    <Tip content={children}>
      <span className="inline-flex cursor-help align-middle text-fg-subtle hover:text-fg-muted">
        <CircleHelp className="size-3.5" aria-label="Explain" />
      </span>
    </Tip>
  );
}

/** ListInput edits a list as comma-separated text (DNS servers, P-CSCFs, TACs). */
export function ListInput({
  value,
  onChange,
  placeholder,
  className,
  invalid,
}: {
  value: readonly string[];
  onChange: (v: string[]) => void;
  placeholder?: string;
  className?: string;
  invalid?: boolean;
}) {
  const [text, setText] = useState(value.join(", "));
  return (
    <Input
      className={cn("mono", className)}
      value={listText(text, value)}
      placeholder={placeholder}
      aria-invalid={invalid || undefined}
      onChange={(e) => {
        setText(e.target.value);
        onChange(parseList(e.target.value));
      }}
    />
  );
}

/** NumberInput keeps what is typed and reports it as an integer (NaN → 0). */
export function NumberInput({
  value,
  onChange,
  min,
  max,
  className,
  invalid,
}: {
  value: number;
  onChange: (v: number) => void;
  min?: number;
  max?: number;
  className?: string;
  invalid?: boolean;
}) {
  return (
    <Input
      type="number"
      inputMode="numeric"
      className={className}
      min={min}
      max={max}
      value={Number.isFinite(value) ? value : ""}
      aria-invalid={invalid || undefined}
      onChange={(e) => {
        const n = parseInt(e.target.value, 10);
        onChange(Number.isNaN(n) ? 0 : n);
      }}
    />
  );
}

/** fieldError is the server's first error for a field, for Field's error prop. */
export function fieldError(ps: Problem[] | null | undefined, field: string): string | undefined {
  return (ps ?? []).find((p) => p.field === field && p.severity === "error")?.message || undefined;
}

/** The server's warnings for a field, for Field's hint. */
export function fieldWarning(ps: Problem[] | null | undefined, field: string): string | undefined {
  return (ps ?? []).find((p) => p.field === field && p.severity !== "error")?.message || undefined;
}
