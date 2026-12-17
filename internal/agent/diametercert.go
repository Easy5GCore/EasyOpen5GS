package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/paulmataruso/easyopen5gs/internal/agentapi"
)

// diameterCertHelper makes sure an NF's freeDiameter certificate is issued
// to its Diameter Identity (installed by packaging/open5gs/install-open5gs.sh).
const diameterCertHelper = "/usr/lib/easyopen5gs/diameter-cert"

// diameterNFs are the NFs with a freeDiameter certificate.
var diameterNFs = []string{"mme", "hss", "smf", "pcrf"}

var reIdentity = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// handleDiameterCert runs the helper for one NF: "kept" when its
// certificate already chains to the core CA and names the identity,
// "issued" when a new key and certificate were made.
func (s *Server) handleDiameterCert(w http.ResponseWriter, r *http.Request) {
	var req agentapi.DiameterCertRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	if !slices.Contains(diameterNFs, req.NF) || len(req.Identity) > 253 || !reIdentity.MatchString(req.Identity) {
		writeErr(w, http.StatusBadRequest, "invalid", fmt.Errorf("nf must be one of %v and identity a lower-case host name", diameterNFs))
		return
	}
	if _, err := os.Stat(diameterCertHelper); err != nil {
		writeErr(w, http.StatusPreconditionFailed, "not_installed", errors.New(diameterCertHelper+" is not installed (run install.sh)"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	out, err := run(ctx, diameterCertHelper, req.NF, req.Identity)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed", err)
		return
	}
	lines := strings.Fields(strings.TrimSpace(out))
	res := ""
	if len(lines) > 0 {
		res = lines[len(lines)-1]
	}
	if res != "kept" && res != "issued" {
		writeErr(w, http.StatusInternalServerError, "failed", fmt.Errorf("diameter-cert printed %q", strings.TrimSpace(out)))
		return
	}
	writeJSON(w, agentapi.DiameterCertResponse{NF: req.NF, Identity: req.Identity, Result: res})
}
