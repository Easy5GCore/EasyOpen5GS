package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
	"github.com/vishvananda/netlink"
)

// The UE TUN (ogstun) is created by systemd-networkd from 99-open5gs.netdev,
// and networkd never changes a device that already exists. The UPF's native
// backend needs a multi-queue TUN and the socket backend a single-queue one
// (the kernel refuses to attach in the other mode), so when the core plan
// switches the backend the deployment asks the agent to delete the device;
// networkd then creates it again from the new file.

// tunName is the only device this endpoint may delete.
const tunName = "ogstun"

// tunFlagMultiQueue is IFF_MULTI_QUEUE (linux/if_tun.h).
const tunFlagMultiQueue = 0x0100

// sysClassNet is where the kernel shows network devices (a test sets it).
var sysClassNet = "/sys/class/net"

// tunMultiQueue reads a TUN device's queue mode from its sysfs tun_flags
// ("0x1102", say). exists is false when there is no such device.
func tunMultiQueue(name string) (exists, multi bool, err error) {
	dir := filepath.Join(sysClassNet, name)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	} else if err != nil {
		return false, false, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "tun_flags"))
	if errors.Is(err, fs.ErrNotExist) {
		return true, false, fmt.Errorf("%s exists but is not a TUN device", name)
	}
	if err != nil {
		return true, false, err
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 0, 32)
	if err != nil {
		return true, false, fmt.Errorf("%s: tun_flags %q: %w", name, strings.TrimSpace(string(b)), err)
	}
	return true, v&tunFlagMultiQueue != 0, nil
}

func (s *Server) handleTunSync(w http.ResponseWriter, r *http.Request) {
	var req agentapi.TunSyncRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	exists, multi, err := tunMultiQueue(tunName)
	if err != nil {
		writeErr(w, http.StatusConflict, "not_tun", err)
		return
	}
	res := agentapi.TunSyncResponse{Existed: exists, MultiQueue: multi, Mismatch: exists && multi != req.MultiQueue}
	if res.Mismatch && !req.DryRun {
		l, err := netlink.LinkByName(tunName)
		if err == nil {
			err = netlink.LinkDel(l)
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "failed", fmt.Errorf("delete %s: %w", tunName, err))
			return
		}
		s.log.Info("deleted the UE TUN for a queue-mode change", "device", tunName, "multi_queue", req.MultiQueue)
		res.Deleted = true
	}
	writeJSON(w, res)
}
