package orders

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

func (h *Handler) deliveryRoutes(r chi.Router) {
	driverManage := h.require(permissions.DriverManage)
	driverRead := h.requireAny(permissions.DriverManage, permissions.DeliveryManage)
	deliveryManage := h.require(permissions.DeliveryManage)
	deliveryExec := h.requireAny(permissions.DeliveryExecute, permissions.DeliveryManage)

	r.With(driverRead).Get("/drivers", h.drivers)
	r.With(driverManage).Post("/drivers", h.createDriver)
	r.With(driverManage).Patch("/drivers/{id}", h.updateDriver)

	r.With(deliveryManage).Get("/delivery-runs", h.deliveryRuns)
	r.With(deliveryManage, h.idempotent).Post("/delivery-runs", h.createDeliveryRun)
	r.With(deliveryManage).Get("/delivery-runs/{id}", h.deliveryRun)
	r.With(deliveryManage).Get("/delivery-runs/{id}/sheet", h.dailySheet)
	r.With(deliveryManage).Post("/delivery-runs/{id}/stops", h.addRunStops)

	r.With(h.require(permissions.DeliveryExecute)).Get("/deliveries/mine", h.myDeliveries)
	r.With(deliveryExec).Post("/delivery-stops/{id}/out", h.startStop)
	r.With(deliveryExec, h.idempotent).Post("/delivery-stops/{id}/delivered", h.deliverStop)
	r.With(deliveryExec).Post("/delivery-stops/{id}/failed", h.failStop)
}

func (h *Handler) requireAny(keys ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a, ok := access.From(r.Context())
			if !ok {
				h.fail(w, r, apperr.New(apperr.KindAuthorization, "FORBIDDEN", "Access denied."))
				return
			}
			for _, k := range keys {
				if a.Perms.Has(k) {
					next.ServeHTTP(w, r)
					return
				}
			}
			h.fail(w, r, apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You don't have permission for this action."))
		})
	}
}

func (h *Handler) drivers(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, DriverListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := DriverFilter{BranchID: fl.UUID("branch_id")}
	if r.URL.Query().Has("active") {
		v := fl.Bool("active", false)
		f.Active = &v
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.Drivers(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) createDriver(w http.ResponseWriter, r *http.Request) {
	var in CreateDriverInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.CreateDriver(r.Context(), in)
	reply(h, w, r, http.StatusCreated, out, err)
}

func (h *Handler) updateDriver(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errDriverNotFound())
		return
	}
	var in UpdateDriverInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.UpdateDriver(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) deliveryRuns(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, DeliveryRunListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := DeliveryRunFilter{
		BranchID: fl.UUID("branch_id"),
		DriverID: fl.UUID("driver_id"),
		Statuses: fl.Enum("status", DeliveryRunStatuses...),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	bad := httpx.FieldErrors{}
	f.From, f.To = dateParam(r, "from", bad), dateParam(r, "to", bad)
	if err := bad.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.DeliveryRuns(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) deliveryRun(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errRunNotFound())
		return
	}
	out, err := h.svc.DeliveryRun(r.Context(), id)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) createDeliveryRun(w http.ResponseWriter, r *http.Request) {
	var in CreateDeliveryRunInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.CreateDeliveryRun(r.Context(), in)
	reply(h, w, r, http.StatusCreated, out, err)
}

func (h *Handler) addRunStops(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errRunNotFound())
		return
	}
	var in AddRunStopsInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.AddRunStops(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) dailySheet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errRunNotFound())
		return
	}
	out, err := h.svc.DailySheet(r.Context(), id)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) myDeliveries(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, DeliveryRunListSpec)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fl := listq.NewFilters(r)
	f := MyDeliveryFilter{
		Statuses: fl.Enum("status", DeliveryStopStatuses...),
	}
	if err := fl.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	bad := httpx.FieldErrors{}
	f.From, f.To = dateParam(r, "from", bad), dateParam(r, "to", bad)
	if err := bad.Err(); err != nil {
		h.fail(w, r, err)
		return
	}
	list, meta, err := h.svc.MyDeliveries(r.Context(), p, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, list, meta)
}

func (h *Handler) startStop(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errStopNotFound())
		return
	}
	var in StopOutInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.StartStop(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) deliverStop(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errStopNotFound())
		return
	}
	var in StopDeliverInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.DeliverStop(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, out, err)
}

func (h *Handler) failStop(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, errStopNotFound())
		return
	}
	var in StopFailInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		h.fail(w, r, err)
		return
	}
	out, err := h.svc.FailStop(r.Context(), id, in)
	reply(h, w, r, http.StatusOK, out, err)
}
