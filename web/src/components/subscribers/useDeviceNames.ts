import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { indexNames, type DevicesView } from "@/lib/device";

/** useDeviceNames reads the device names EasyIMS reported over the link
 * (GET /subscribers/devices). Undefined until loaded or without
 * subscribers.read; an error just leaves the TAC labels. */
export function useDeviceNames() {
  const can = useCan();
  const q = useQuery({
    queryKey: ["subscriber-devices"],
    queryFn: () => unwrap(api.GET("/subscribers/devices")) as Promise<DevicesView>,
    enabled: can("subscribers.read"),
    retry: false,
    refetchInterval: 30_000,
  });
  return useMemo(() => indexNames(q.data), [q.data]);
}
