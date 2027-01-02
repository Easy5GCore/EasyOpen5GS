package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/owner"
)

// Owned areas (EasyManager architecture 8.1). While an EasyManager owns
// this core, every operation in ownedOps answers 409 managed_by_easymanager
// unless the caller is the owner's token or an SSO session the owner opened
// (owner.Passes). The check is one huma middleware, attached to each owned
// operation when it is registered (guardOwned), so no handler carries it;
// TestEveryWriteIsOwnedOrExempt makes a new endpoint decide.
//
// A caller who lacks the operation's permission still gets the handler's
// 401 or 403, not the 409.

// ownedOps maps each owned operation to its area.
var ownedOps = map[string]owner.Area{
	// The core plan and site, the deployment, the SUCI keys.
	"deployCore": owner.AreaCore, "putCoreIMS": owner.AreaCore, "putCoreSite": owner.AreaCore,
	"generateSUCIKey": owner.AreaCore, "createDefaultSUCIKeys": owner.AreaCore, "importSUCIKey": owner.AreaCore,
	"deleteSUCIKey": owner.AreaCore, "updateSUCIKey": owner.AreaCore, "reinstateSUCIKey": owner.AreaCore,
	"retireSUCIKey": owner.AreaCore, "discardSUCI": owner.AreaCore,
	// Host networking and routing.
	"applyNetwork": owner.AreaNetwork, "confirmNetwork": owner.AreaNetwork, "revertNetwork": owner.AreaNetwork,
	"dismissRestoredNetwork": owner.AreaNetwork,
	// The HA pair (not maintenance on/off).
	"cancelHAJoinCode": owner.AreaHA, "cancelHAPairing": owner.AreaHA, "confirmHAPairing": owner.AreaHA,
	"createHAJoinCode": owner.AreaHA, "dissolveHAPair": owner.AreaHA, "forceHARelease": owner.AreaHA,
	"finishHALeave": owner.AreaHA, "rekeyHAPairLink": owner.AreaHA, "reseedHAStandby": owner.AreaHA,
	"retryHAPairing": owner.AreaHA, "startHAPairing": owner.AreaHA, "setHATransitBFD": owner.AreaHA,
	"setHAUpstream": owner.AreaHA, "switchoverHA": owner.AreaHA, "switchoverHACluster": owner.AreaHA,
	"putHAClusterEPDG": owner.AreaHA, "deleteHAEPDGSwitchoverKey": owner.AreaHA, "setHAEPDGSwitchoverKey": owner.AreaHA,
	"putHAClusterAGW": owner.AreaHA, "deleteHAAGWSwitchoverKey": owner.AreaHA, "setHAAGWSwitchoverKey": owner.AreaHA,
	// The EasyIMS link, as an administrator manages it.
	"deleteLink": owner.AreaLinks, "approveLinkChange": owner.AreaLinks, "rejectLinkChange": owner.AreaLinks,
	"linkRevokePairingCodes": owner.AreaLinks, "linkMintPairingCode": owner.AreaLinks, "putLinkSettings": owner.AreaLinks,
	// EasyDNS ownership, the handover and its network.
	"adoptEasyDNS": owner.AreaDNS, "applyEasyDNSHandover": owner.AreaDNS, "rollbackEasyDNSHandover": owner.AreaDNS,
	"applyEasyDNSNetwork": owner.AreaDNS, "releaseEasyDNS": owner.AreaDNS, "retryEasyDNS": owner.AreaDNS,
	"switchoverEasyDNS": owner.AreaDNS,
	// Backup settings, schedules, targets and the restore.
	"putBackupSchedule": owner.AreaBackup, "generateBackupAgeKey": owner.AreaBackup, "putBackupSettings": owner.AreaBackup,
	"createBackupTarget": owner.AreaBackup, "deleteBackupTarget": owner.AreaBackup, "updateBackupTarget": owner.AreaBackup,
	"acceptBackupTargetHostKey": owner.AreaBackup, "rotateBackupTargetKey": owner.AreaBackup, "restoreFullBackup": owner.AreaBackup,
	// Every product config page: components (settings, drafts, Advanced files, rollback), chrony, secrets, history.
	"changeChronyConfig": owner.AreaConfig, "uploadNTSCert": owner.AreaConfig, "issueNTSCert": owner.AreaConfig,
	"removeNTSCert": owner.AreaConfig, "applyDraft": owner.AreaConfig, "discardDraft": owner.AreaConfig,
	"putDraftFile": owner.AreaConfig, "rebaseDraft": owner.AreaConfig, "changeSettings": owner.AreaConfig,
	"reviewDraft": owner.AreaConfig, "reviewDraftResolved": owner.AreaConfig, "rollback": owner.AreaConfig,
	"restoreRevision": owner.AreaConfig, "rollbackHistory": owner.AreaConfig, "runHistoryScrub": owner.AreaConfig,
	"setSecret": owner.AreaConfig, "rotateSecret": owner.AreaConfig,
	// Host settings, time, TLS, log shipping.
	"putHostSettings": owner.AreaSystem, "putHostTime": owner.AreaSystem, "setHostTime": owner.AreaSystem,
	"syncHostTime": owner.AreaSystem, "uploadTLS": owner.AreaSystem, "issueTLS": owner.AreaSystem, "stageTLS": owner.AreaSystem, "activateTLS": owner.AreaSystem, "discardStagedTLS": owner.AreaSystem,
	"putSwap": owner.AreaSystem, "putSysctl": owner.AreaSystem, "putAccess": owner.AreaSystem, "putOSUpdatePolicy": owner.AreaSystem,
	"applyOSUpdates": owner.AreaSystem, "growStorage": owner.AreaSystem,
	"createLogDestination": owner.AreaSystem, "deleteLogDestination": owner.AreaSystem, "updateLogDestination": owner.AreaSystem,
	"acceptLogDestinationHostKey": owner.AreaSystem, "rotateLogDestinationKey": owner.AreaSystem,
}

// Why an operation that writes is not owned.
const (
	exPublic  = "public: no sign-in, no configuration"
	exAccount = "the signed-in person's own account: password, second factor, passkeys, API tokens"
	exUsers   = "local users, roles, service accounts and the sign-in policy"
	exSubs    = "subscribers (EasyManager may write them too)"
	exAck     = "alert acknowledgement"
	exMaint   = "maintenance on/off"
	exDiag    = "diagnostics and tools: iperf, speed tests, tests of a destination, lookups"
	exPreview = "a preview, inspection or capture: it changes no configuration"
	exOps     = "an operational action, not a configuration change: backup files, service and radio actions, reboot, release upload and install"
	exPeer    = "the peer protocol, called by the linked EasyIMS or EasyDNS or by the HA peer, never from a configuration page"
	exOwner   = "the ownership's own operations: they check the owner themselves"
)

// exemptOps are the operations that write but are not owned, with the reason.
var exemptOps = map[string]string{
	// Public.
	"login": exPublic, "loginPasskey": exPublic, "loginPasskeyOptions": exPublic, "loginTOTP": exPublic, "logout": exPublic,
	"passkeySignIn": exPublic, "passkeySignInOptions": exPublic, "createFirstAdmin": exPublic,
	// The person's own account.
	"addPasskey": exAccount, "beginPasskeyRegistration": exAccount, "renamePasskey": exAccount, "deletePasskey": exAccount,
	"changeOwnPassword": exAccount, "beginTOTP": exAccount, "confirmTOTP": exAccount, "disableTOTP": exAccount,
	"createToken": exAccount, "revokeToken": exAccount,
	// Local users.
	"setSignInPolicy": exUsers, "createRole": exUsers, "deleteRole": exUsers, "updateRole": exUsers,
	"createServiceAccount": exUsers, "deleteServiceAccount": exUsers, "updateServiceAccount": exUsers,
	"createServiceAccountToken": exUsers, "revokeServiceAccountToken": exUsers, "rotateServiceAccountToken": exUsers,
	"createUser": exUsers, "deleteUser": exUsers, "updateUser": exUsers, "resetUserMFA": exUsers, "setUserPassword": exUsers,
	// Subscribers.
	"createSubscriber": exSubs, "deleteSubscribers": exSubs, "exportSubscribers": exSubs, "importSubscribers": exSubs,
	"deleteSubscriber": exSubs, "updateSubscriber": exSubs,
	// Acknowledgement and maintenance.
	"acknowledgeCoreCrashes": exAck, "setHAMaintenance": exMaint,
	// Diagnostics and tools.
	"deleteIPerfTests": exDiag, "startIPerfRun": exDiag, "stopIPerfRun": exDiag, "changeIPerfSettings": exDiag,
	"deleteIPerfTest": exDiag, "deleteSpeedTests": exDiag, "changeSpeedTestSettings": exDiag, "deleteSpeedTest": exDiag,
	"startNetMon": exDiag, "stopNetMon": exDiag,
	"shipLogDestination": exDiag, "testLogDestination": exDiag, "fetchLogDestinationHostKey": exDiag,
	"testBackupTarget": exDiag, "fetchBackupTargetHostKey": exDiag, "runLinkChecks": exDiag, "linkDNSLookup": exDiag,
	"refreshBGPNeighbor": exDiag, "lookupEasyDNS": exDiag,
	"runDiagPing": exDiag, "runDiagTraceroute": exDiag, "runDiagDig": exDiag, "runDiagPort": exDiag, "runDiagDump": exDiag,
	"runDiagSockets": exDiag, "runDiagJournal": exDiag, "startDiagCapture": exDiag, "cancelDiagJob": exDiag,
	"deleteDiagCapture": exDiag, "startSupportBundle": exDiag, "deleteSupportBundle": exDiag,
	// Previews.
	"allocateCoreAddresses": exPreview, "previewCore": exPreview, "previewNetwork": exPreview, "captureRoutingDrift": exPreview,
	"previewEasyDNSNetwork": exPreview, "inspectEasyDNSCodes": exPreview, "previewHistoryRollback": exPreview,
	"previewRollback": exPreview, "inspectFullBackup": exPreview, "discardFullBackupInspection": exPreview,
	// Operational actions.
	"createFullBackup": exOps, "runBackupNow": exOps, "uploadFullBackup": exOps, "deleteFullBackup": exOps,
	"setCoreRANBlock": exOps, "putFedHost": exOps, "deleteFedHost": exOps, "restartCoreMobility": exOps, "serviceAction": exOps, "restartOSUpdateServices": exOps,
	"rebootHost": exOps, "shutdownHost": exOps, "confirmOSJob": exOps, "revertOSJob": exOps, "cancelOSJob": exOps, "uploadRelease": exOps, "deleteRelease": exOps, "startUpgrade": exOps, "rollbackUpgrade": exOps,
	// Peer protocols.
	"haPeerBundle": exPeer, "postHAPeerAudit": exPeer, "haPeerHello": exPeer, "haPeerRekey": exPeer, "haPeerRetry": exPeer,
	"postLinkClusterSwitchover": exPeer, "linkRestartMobility": exPeer, "linkDevices": exPeer, "linkHeartbeat": exPeer,
	"putLinkIMS": exPeer, "applyLinkIMS": exPeer, "putLinkIMSDNS": exPeer, "previewLinkIMS": exPeer, "linkPair": exPeer,
	"postLinkPairState": exPeer, "linkSubscribersIMSAccess": exPeer, "linkSubscriberKeys": exPeer,
	"postLinkSwitchoverResult": exPeer, "rotateLinkToken": exPeer, "linkUnpair": exPeer,
	// Ownership.
	"createOwnerCode": exOwner, "revokeOwnerCode": exOwner, "ownerClaimHello": exOwner, "ownerClaim": exOwner,
	"updateOwner": exOwner, "createOwnerDNSSSO": exOwner, "createOwnerDNSTransfer": exOwner, "rotateOwnerToken": exOwner, "createOwnerSSO": exOwner, "releaseOwner": exOwner, "createOwnerPinAck": exOwner,
}

// guardOwned is an OnAddOperation hook: it attaches the owned check to
// each owned operation.
func (s *Server) guardOwned(_ *huma.OpenAPI, op *huma.Operation) {
	area, ok := ownedOps[op.OperationID]
	if !ok {
		return
	}
	if op.Extensions == nil {
		op.Extensions = map[string]any{}
	}
	op.Extensions["x-owned-area"] = string(area)
	id := op.OperationID
	op.Middlewares = append(op.Middlewares, func(hc huma.Context, next func(huma.Context)) {
		if err := s.ownedCheck(hc.Context(), id, area); err != nil {
			writeProblemCtx(hc, err)
			return
		}
		next(hc)
	})
}

// ownedCheck is nil when this core has no owner, the caller is not signed
// in or lacks the operation's permission (the handler answers), or the
// caller is the owner's token or an SSO session; otherwise 409.
func (s *Server) ownedCheck(ctx context.Context, opID string, area owner.Area) *ProblemDetails {
	if s.d.Owner == nil {
		return nil
	}
	p := principalFrom(ctx)
	if p == nil {
		return nil
	}
	for _, perm := range operationAuth[opID].Permissions {
		if !p.Can(auth.Permission(perm)) {
			return nil
		}
	}
	rec, err := s.d.Owner.Current(ctx)
	if err != nil {
		s.d.Log.Error("owned check: owner record", "err", err)
		return problem(http.StatusInternalServerError, "", "reading the owner record failed; see the easyopen5gs-api log")
	}
	if rec == nil || owner.Passes(rec, p) {
		return nil
	}
	return managedProblem(rec, "change "+area.Label()+" there, or release this core under Administration → Owner.")
}

// writeProblemCtx writes a problem from a huma middleware.
func writeProblemCtx(hc huma.Context, p *ProblemDetails) {
	for k, v := range p.GetHeaders() {
		for _, x := range v {
			hc.AppendHeader(k, x)
		}
	}
	hc.SetHeader("Content-Type", "application/problem+json")
	hc.SetStatus(p.Status)
	b, _ := json.Marshal(p)
	_, _ = hc.BodyWriter().Write(append(b, '\n'))
}

// personalPath: what an SSO session never reaches: the owner account's
// own password, second factor, passkeys and API tokens.
func personalPath(path string) bool {
	p := strings.TrimPrefix(path, "/api/v1")
	return p == "/auth/password" || strings.HasPrefix(p, "/auth/totp") || strings.HasPrefix(p, "/auth/passkeys") ||
		p == "/tokens" || strings.HasPrefix(p, "/tokens/")
}
