package tools

import (
	"fmt"
	"sort"
	"strings"

	"github.com/yosoyjaff/computer-use/go/internal/core"
)

// desktopStatusWithClaims is desktop_status plus this agent's name and every live claim.
type desktopStatusWithClaims struct {
	core.DesktopSessionStatus
	AgentName string             `json:"agentName"`
	Claims    []core.WindowClaim `json:"claims"`
}

func (h *Handler) desktopStatus(st core.DesktopSessionStatus) desktopStatusWithClaims {
	claims := h.claims.All()
	if claims == nil {
		claims = []core.WindowClaim{}
	}
	return desktopStatusWithClaims{DesktopSessionStatus: st, AgentName: core.AgentName(), Claims: claims}
}

// claimTarget applies acquire_desktop's scope/window_id to app and returns a summary sentence.
func (h *Handler) claimTarget(app core.AppInfo, args map[string]any) (string, error) {
	scope := "window"
	if s := optString(args, "scope"); s != nil {
		scope = *s
	}
	switch scope {
	case "none":
		return "", nil
	case "app":
		c, err := h.claims.Claim(app.PID, nil, app.LocalizedName, nil)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf(" Claimed all windows of %s as '%s'.", app.Name(), c.Agent), nil
	case "window":
	default:
		return "", core.ErrInvalidArgument("scope must be 'window', 'app', or 'none'.")
	}

	var windowID *uint32
	if w := optInt(args, "window_id"); w != nil {
		id := uint32(*w)
		windowID = &id
	} else {
		windowID = h.targetWindow(app.PID, nil)
	}
	if windowID == nil {
		return "", core.Errf("%s has no on-screen window to claim. Open one or pass scope=\"app\".", app.Name())
	}
	var title *string
	if wins, err := h.b.ListWindows(&app.PID); err == nil {
		for _, w := range wins {
			if w.WindowID == *windowID {
				title = w.Title
			}
		}
	}
	c, err := h.claims.Claim(app.PID, windowID, app.LocalizedName, title)
	if err != nil {
		return "", err
	}
	return " Claimed " + strings.TrimPrefix(describeClaim(c), c.Agent+" (this agent): ") + fmt.Sprintf(" as '%s'.", c.Agent), nil
}

func describeClaim(c core.WindowClaim) string {
	who := c.Agent
	if c.OwnedByThisAgent {
		who += " (this agent)"
	}
	app := fmt.Sprintf("PID=%d", c.TargetPID)
	if c.AppName != nil {
		app = *c.AppName
	}
	target := "all windows"
	if c.WindowID != nil {
		target = fmt.Sprintf("window %d", *c.WindowID)
		if c.WindowTitle != nil && *c.WindowTitle != "" {
			target += fmt.Sprintf(" '%s'", *c.WindowTitle)
		}
	}
	return fmt.Sprintf("%s: %s %s", who, app, target)
}

func otherAgents(claims []core.WindowClaim) string {
	seen := map[string]bool{}
	var names []string
	for _, c := range claims {
		if !c.OwnedByThisAgent && !seen[c.Agent] {
			seen[c.Agent] = true
			names = append(names, c.Agent)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return " Other active agents: " + strings.Join(names, ", ") + "."
}
