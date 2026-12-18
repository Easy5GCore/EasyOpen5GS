package api

// The device names behind the subscribers: EasyIMS posts them over the link
// (POST /link/devices, link token), the Subscribers page reads them
// (GET /subscribers/devices, subscribers.read).

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Easy5GCore/EasyOpen5GS/internal/auth"
	"github.com/Easy5GCore/EasyOpen5GS/internal/link"
)

func (s *Server) registerDevices() {
	type putIn struct {
		Body link.DevicesRequest
	}
	huma.Register(s.api, huma.Operation{OperationID: "linkDevices", Method: http.MethodPost, Path: "/link/devices", Tags: linkTags,
		Summary: "EasyIMS's device names, per IMSI",
		Description: "Link token. The phone behind each subscriber as EasyIMS reads it from the SIP User-Agent of the REGISTER (name, vendor, model, " +
			"OS, and the IMEI's TAC when the REGISTER carried one). The core keeps the last report per IMSI and learns TAC to model, so another SIM in " +
			"the same model is named too. Optional: an EasyIMS that never calls it changes nothing. 422 link.devices_too_many above 5000 devices; " +
			"entries with a bad IMSI or no name are skipped."},
		func(ctx context.Context, in *putIn) (*struct{ Body *link.DevicesResult }, error) {
			l, err := s.linkPeer(ctx)
			if err != nil {
				return nil, err
			}
			svc, err := s.linkSvc()
			if err != nil {
				return nil, err
			}
			r, err := svc.PutDevices(ctx, l, in.Body)
			if err != nil {
				return nil, s.linkErr(err)
			}
			return &struct{ Body *link.DevicesResult }{Body: r}, nil
		})

	huma.Register(s.api, huma.Operation{OperationID: "listSubscriberDevices", Method: http.MethodGet, Path: "/subscribers/devices", Tags: []string{"subscribers"},
		Summary: "The device name of each subscriber, as EasyIMS reports it",
		Description: "The last device EasyIMS saw behind each IMSI (from its SIP registration), and the model each TAC was seen as. source.stale is true " +
			"when the link is unreachable or was removed: the names are then the last known ones."},
		func(ctx context.Context, _ *struct{}) (*struct{ Body *link.DevicesView }, error) {
			if _, err := require(ctx, auth.PermSubscribersRead); err != nil {
				return nil, err
			}
			svc, err := s.linkSvc()
			if err != nil {
				return &struct{ Body *link.DevicesView }{Body: &link.DevicesView{Devices: []link.Device{}, TACs: []link.TACName{}, Source: link.DevicesSource{Link: "none", Stale: true}}}, nil
			}
			v, err := svc.DevicesView(ctx)
			if err != nil {
				return nil, s.internal(err)
			}
			return &struct{ Body *link.DevicesView }{Body: v}, nil
		})
}
