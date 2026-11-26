package models

import (
	"errors"
	"strings"
)

type LayoutDesignChargeRequest struct {
	Operation     string `json:"operation"`
	Credits       int    `json:"credits"`
	ProcessTimeMS int64  `json:"processTimeMs,omitempty"`
	RequestID     string `json:"requestId,omitempty"`
}

func (r *LayoutDesignChargeRequest) Validate() error {
	r.Operation = strings.TrimSpace(strings.ToLower(r.Operation))
	switch r.Operation {
	case "plan", "design", "scene", "edit":
	default:
		return errors.New("operation must be plan, design, scene, or edit")
	}
	if r.Credits < 1 || r.Credits > 2 {
		return errors.New("credits must be between 1 and 2")
	}
	if r.Operation == "edit" && r.Credits != 1 && r.Credits != 2 {
		return errors.New("edit operations require 1 or 2 credits")
	}
	if r.Operation != "edit" && r.Credits != 1 {
		return errors.New("generation operations require 1 credit")
	}
	return nil
}

type LayoutDesignChargeResponse struct {
	Message          string `json:"message"`
	RemainingCredits int    `json:"remainingCredits"`
	CreditsCharged   int    `json:"creditsCharged"`
}
