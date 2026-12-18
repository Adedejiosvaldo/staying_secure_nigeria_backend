package tripmode

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// HTTP wires Trip Mode into a gin router.
type HTTP struct {
	Svc *Service
	// InviteCode, when set, must be sent to register. It keeps strangers from
	// spending the SMS budget during the closed test.
	InviteCode string
}

const ctxDevice = "tripmode.device"

// Routes adds the Version 1 API under g (for example /v1).
func (h *HTTP) Routes(g *gin.RouterGroup) {
	g.POST("/devices", h.register)

	auth := g.Group("", h.auth)
	auth.DELETE("/devices/me", h.deleteMe)
	auth.POST("/trips", h.startTrip)
	auth.GET("/trips/active", h.activeTrip)
	auth.POST("/trips/:id/ping", h.ping)
	auth.POST("/trips/:id/ok", h.ok)
	auth.POST("/trips/:id/end", h.end)
}

func (h *HTTP) auth(c *gin.Context) {
	hdr := c.GetHeader("Authorization")
	token, ok := strings.CutPrefix(hdr, "Bearer ")
	if !ok || token == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "sign-in token missing"})
		return
	}
	dev, err := h.Svc.Store.DeviceByTokenHash(c, HashToken(token))
	if err != nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "sign-in token not recognised"})
		return
	}
	c.Set(ctxDevice, dev)
	c.Next()
}

func device(c *gin.Context) *Device { return c.MustGet(ctxDevice).(*Device) }

func (h *HTTP) fail(c *gin.Context, err error) {
	var br badRequest
	switch {
	case errors.As(err, &br):
		c.JSON(http.StatusBadRequest, gin.H{"error": br.msg})
	case errors.Is(err, ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "trip not found"})
	case errors.Is(err, ErrActiveTrip):
		c.JSON(http.StatusConflict, gin.H{"error": "you already have a trip running; end it first"})
	default:
		h.Svc.Log.Printf("tripmode: %s %s: %v", c.Request.Method, c.FullPath(), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "something went wrong on our side"})
	}
}

type registerReq struct {
	Name       string `json:"name"`
	Phone      string `json:"phone"`
	InviteCode string `json:"invite_code"`
}

func (h *HTTP) register(c *gin.Context) {
	var req registerReq
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, invalid("request body is not valid JSON"))
		return
	}
	if h.InviteCode != "" && subtle.ConstantTimeCompare([]byte(req.InviteCode), []byte(h.InviteCode)) != 1 {
		c.JSON(http.StatusForbidden, gin.H{"error": "invite code not recognised"})
		return
	}
	dev, token, err := h.Svc.Register(c, req.Name, req.Phone)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"device_id": dev.ID, "token": token})
}

func (h *HTTP) deleteMe(c *gin.Context) {
	if err := h.Svc.DeleteDevice(c, device(c)); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// tripView is what the app sees of its own trip. Nobody else can read a trip.
type tripView struct {
	ID          string    `json:"id"`
	Destination string    `json:"destination"`
	ETA         time.Time `json:"eta"`
	StartedAt   time.Time `json:"started_at"`
	Contacts    []Contact `json:"contacts"`
	Details     Details   `json:"details"`
	RiskyRoute  bool      `json:"risky_route"`
	LastSeenAt  time.Time `json:"last_seen_at"`
	Stage       int       `json:"stage"`
	StageName   string    `json:"stage_name"`
	AlertsSent  bool      `json:"alerts_sent"`
	// HighRiskNow is true when a silent phone would get the fast alert.
	HighRiskNow bool `json:"high_risk_now"`
	// IfSilent lists what happens, and when, if the phone goes quiet now.
	IfSilent []PlannedStep `json:"if_silent"`
}

var stageNames = map[int]string{
	StageNormal: "normal", StageChecked: "checked_you", StageSoftNote: "contacts_noted", StageFullAlert: "full_alert",
}

func (h *HTTP) view(t *Trip) tripView {
	steps, high := Plan(t, h.Svc.Now(), h.Svc.Corridors, h.Svc.Dark, h.Svc.Ladder)
	if steps == nil {
		steps = []PlannedStep{}
	}
	return tripView{
		HighRiskNow: high, IfSilent: steps,
		ID: t.ID, Destination: t.Destination, ETA: t.ETA, StartedAt: t.StartedAt, Contacts: t.Contacts,
		Details: t.Details, RiskyRoute: t.RiskyRoute, LastSeenAt: t.LastSeenAt, Stage: t.Stage,
		StageName: stageNames[t.Stage], AlertsSent: t.Counters.SoftNotes > 0 || t.Counters.FullAlerts > 0,
	}
}

func (h *HTTP) startTrip(c *gin.Context) {
	var req StartRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		h.fail(c, invalid("trip details are not valid JSON"))
		return
	}
	t, err := h.Svc.StartTrip(c, device(c), req)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, h.view(t))
}

func (h *HTTP) activeTrip(c *gin.Context) {
	t, err := h.Svc.Store.ActiveTrip(c, device(c).ID)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, h.view(t))
}

func (h *HTTP) ping(c *gin.Context) {
	var f Fix
	if err := c.ShouldBindJSON(&f); err != nil {
		h.fail(c, invalid("location is not valid JSON"))
		return
	}
	if err := h.Svc.Ping(c, device(c), c.Param("id"), f); err != nil {
		h.fail(c, err)
		return
	}
	// Answer with the trip so the app can show the ladder without a second call.
	t, err := h.Svc.Store.ActiveTrip(c, device(c).ID)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, h.view(t))
}

type okReq struct {
	ExtendMinutes int `json:"extend_minutes"`
}

func (h *HTTP) ok(c *gin.Context) {
	var req okReq
	_ = c.ShouldBindJSON(&req) // body is optional
	if err := h.Svc.OK(c, device(c), c.Param("id"), time.Duration(req.ExtendMinutes)*time.Minute); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *HTTP) end(c *gin.Context) {
	var req EndRequest
	_ = c.ShouldBindJSON(&req)
	if err := h.Svc.End(c, device(c), c.Param("id"), req); err != nil {
		h.fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
