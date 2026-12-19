package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/user"
	"strconv"

	"github.com/Easy5GCore/EasyOpen5GS/internal/appconfig"
	"github.com/Easy5GCore/EasyOpen5GS/internal/ha"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hadb"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanet"
	"github.com/Easy5GCore/EasyOpen5GS/internal/hanode"
	"github.com/Easy5GCore/EasyOpen5GS/internal/logging"
	"github.com/Easy5GCore/EasyOpen5GS/internal/version"
)

// haCommand runs the high-availability controller (easyopen5gs-ha.service).
// A host without a node identity (/etc/easyopen5gs/node.yaml) is a single
// node: it exits at once, successfully.
func haCommand(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("ha", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "configuration file (log settings)")
	nodePath := fs.String("node", hanode.Path, "node identity file")
	keyPath := fs.String("key", ha.PairKeyFile, "pair key file")
	fencePath := fs.String("fence", ha.FenceFile, "fencing settings file")
	serviceUser := fs.String("user", "easyopen5gs", "the user easyopen5gs-api runs as; it may use the control socket")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := appconfig.Load(*cfgPath)
	if err != nil {
		cfg = appconfig.Defaults()
	}
	log := logging.New(logging.Options{Level: logging.ParseLevel(cfg.Log.Level), JSON: cfg.Log.JSON})

	node, err := hanode.Load(*nodePath)
	if errors.Is(err, hanode.ErrNotPaired) {
		log.Info("single node (no node identity): the HA controller has nothing to do", "file", *nodePath)
		return nil
	}
	if err != nil {
		return fmt.Errorf("node identity: %w", err)
	}
	key, err := ha.LoadPairKey(*keyPath)
	if err != nil {
		return fmt.Errorf("pair key: %w", err)
	}

	// Fencing: without it the pair still switches over and recovers from
	// a both-standby state, but never takes over a lost peer. Broken
	// settings do not stop the controller (its heartbeats keep the peer
	// from taking this node for dead): every fencing attempt and the
	// fencing test report them instead.
	var fencer ha.Fencer
	if fc, err := ha.LoadFenceConfig(*fencePath); errors.Is(err, os.ErrNotExist) {
		log.Warn("fencing is not configured: a lost peer will not be taken over", "file", *fencePath)
	} else if err != nil {
		log.Error("fencing settings", "err", err)
		fencer = ha.UnusableFencer(fmt.Errorf("fencing settings: %w", err))
	} else if node.Peer.VMID != 0 && node.Peer.VMID != fc.PeerVMID {
		err := fmt.Errorf("fencing settings: peer_vmid %d, but the node identity says the peer is VM %d", fc.PeerVMID, node.Peer.VMID)
		log.Error("fencing settings", "err", err)
		fencer = ha.UnusableFencer(err)
	} else if px, err := ha.NewProxmox(fc); err != nil {
		log.Error("fencing settings", "err", err)
		fencer = ha.UnusableFencer(fmt.Errorf("fencing settings: %w", err))
	} else {
		fencer = px
	}

	// The network/services and database parts of the pair.
	network, err := hanet.New(node)
	if err != nil {
		return fmt.Errorf("network actions: %w", err)
	}
	data, err := hadb.New(node)
	if err != nil {
		return fmt.Errorf("data actions: %w", err)
	}
	actions, err := ha.NewActions(network, data, fencer)
	if err != nil {
		return err
	}

	gid := -1
	var uids []uint32
	if u, err := user.Lookup(*serviceUser); err == nil {
		if n, err := strconv.ParseUint(u.Uid, 10, 32); err == nil {
			uids = append(uids, uint32(n))
		}
		if g, err := strconv.Atoi(u.Gid); err == nil {
			gid = g
		}
	} else {
		log.Warn("service user not found; only root may use the control socket", "user", *serviceUser)
	}
	ctl, err := ha.New(ha.Config{
		Node:        node,
		Key:         key,
		Actions:     actions,
		Log:         log,
		SocketGID:   gid,
		AllowedUIDs: uids,
	})
	if err != nil {
		return err
	}
	log.Info("starting the HA controller", "version", version.Version, "node", string(node.ID), "peer", string(node.Peer.ID))
	return ctl.Run(ctx)
}
