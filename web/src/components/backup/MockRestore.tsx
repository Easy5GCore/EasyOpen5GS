import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { api, unwrap, type Schemas } from "@/lib/api";
import { Badge, Callout, Empty, ErrorBox, Spinner, Switch, Table, Td, Th } from "@/components/ui";
import { DiffViewer } from "@/components/monaco/editors";
import { countsLine, diffNotices, statusInfo, visibleItems, type MockItem } from "@/lib/mockrestore";

type Detail = Schemas["MockItemDetail"];

/**
 * MockRestore lists every file and database part a restore of the staged
 * backup would write, against this host, and opens a read-only side-by-side
 * diff ("Now" on the left, "Backup" on the right) for each. Nothing is
 * restored: the host's databases are only read.
 */
export function MockRestore({ stage }: { stage: string }) {
  const [showAll, setShowAll] = useState(false);
  const [open, setOpen] = useState<MockItem>();
  const list = useQuery({
    queryKey: ["backup-mock-items", stage],
    queryFn: () =>
      unwrap(api.GET("/backups/full/inspect/{stage}/items", { params: { path: { stage } } })),
    staleTime: Infinity,
    retry: false,
  });
  const detail = useQuery({
    queryKey: ["backup-mock-item", stage, open?.id],
    enabled: !!open,
    queryFn: () =>
      unwrap(
        api.GET("/backups/full/inspect/{stage}/items/{id}", {
          params: { path: { stage, id: open!.id } },
        }),
      ),
    staleTime: Infinity,
    retry: false,
  });

  if (list.isPending) {
    return (
      <div className="flex items-center gap-2 text-[13px] text-fg-muted">
        <Spinner /> Reading this host's databases and files to compare…
      </div>
    );
  }
  if (list.error) return <ErrorBox error={list.error} />;
  const all: MockItem[] = list.data.items;
  const rows = visibleItems(all, showAll);
  const d: Detail | undefined = detail.data;
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-[13px] font-medium">
          Mock Restore: <span className="font-normal text-fg-muted">{countsLine(all)}</span>
        </p>
        <Switch checked={showAll} onCheckedChange={setShowAll} label="Show All" />
      </div>
      <p className="text-[12.5px] text-fg-muted">
        Nothing is restored. This compares what the backup holds with this host now; click an item to
        see the difference.
      </p>
      <div className="max-h-[34vh] overflow-auto rounded-md border border-line">
        {rows.length === 0 ? (
          <Empty title="No Differences">Every item is identical or kept. Turn on Show All to list them.</Empty>
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>Item</Th>
                <Th>Kind</Th>
                <Th>Status</Th>
                <Th>Summary</Th>
              </tr>
            </thead>
            <tbody>
              {rows.map((it) => {
                const s = statusInfo(it.status);
                return (
                  <tr
                    key={it.id}
                    onClick={() => setOpen(it)}
                    className={
                      "cursor-pointer hover:bg-surface-2 " + (open?.id === it.id ? "bg-surface-2" : "")
                    }
                  >
                    <Td className="mono text-[12.5px]">{it.name}</Td>
                    <Td className="text-[12.5px]">{it.kind}</Td>
                    <Td>
                      <Badge tone={s.tone} title={s.hint}>
                        {s.label}
                      </Badge>
                    </Td>
                    <Td className="text-[12.5px] text-fg-muted">{it.summary}</Td>
                  </tr>
                );
              })}
            </tbody>
          </Table>
        )}
      </div>
      {open && (
        <div className="space-y-2">
          <div className="flex items-center justify-between text-[13px]">
            <span>
              <span className="mono">{open.name}</span>
            </span>
            <button type="button" className="text-accent hover:underline" onClick={() => setOpen(undefined)}>
              Close
            </button>
          </div>
          {detail.isPending && (
            <div className="flex items-center gap-2 text-[13px] text-fg-muted">
              <Spinner /> Loading…
            </div>
          )}
          {detail.error && <ErrorBox error={detail.error} />}
          {d && (
            <>
              {diffNotices(d, open.diffable).map((n) => (
                <Callout key={n} tone="info" title="Note">
                  {n}
                </Callout>
              ))}
              {open.diffable ? (
                <>
                  <div className="grid grid-cols-2 text-xs font-medium text-fg-muted">
                    <span>Now</span>
                    <span>Backup</span>
                  </div>
                  <div className="h-[340px] overflow-hidden rounded-md border border-line">
                    <DiffViewer original={d.current} modified={d.backup} language={d.language} path={d.id} />
                  </div>
                </>
              ) : (
                <p className="text-[12.5px] text-fg-muted">{open.summary}</p>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}
