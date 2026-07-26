package models

import (
	"errors"
	"fmt"
	"strings"
)

type ServicePolicy struct {
	Limits  *ServicePolicyLimits  `bson:"limits,omitempty" json:"limits,omitempty"`
	Pricing *ServicePolicyPricing `bson:"pricing,omitempty" json:"pricing,omitempty"`
	Runtime *ServicePolicyRuntime `bson:"runtime,omitempty" json:"runtime,omitempty"`
	Notes   string                `bson:"notes,omitempty" json:"notes,omitempty"`
}

type ServicePolicyLimits struct {
	MaxUploadSizeMB *int     `bson:"maxUploadSizeMB,omitempty" json:"maxUploadSizeMB,omitempty"`
	MaxPages        *int     `bson:"maxPages,omitempty" json:"maxPages,omitempty"`
	MaxFiles        *int     `bson:"maxFiles,omitempty" json:"maxFiles,omitempty"`
	AllowedFormats  []string `bson:"allowedFormats,omitempty" json:"allowedFormats,omitempty"`
}

type ServicePolicyPricing struct {
	Mode             string `bson:"mode,omitempty" json:"mode,omitempty"`
	CreditsPerHit    *int   `bson:"creditsPerHit,omitempty" json:"creditsPerHit,omitempty"`
	CreditsPerPage   *int   `bson:"creditsPerPage,omitempty" json:"creditsPerPage,omitempty"`
	StartupCredits   *int   `bson:"startupCredits,omitempty" json:"startupCredits,omitempty"`
	CreditsPerMinute *int   `bson:"creditsPerMinute,omitempty" json:"creditsPerMinute,omitempty"`
}

type ServicePolicyRuntime struct {
	RequiresSession       *bool                   `bson:"requiresSession,omitempty" json:"requiresSession,omitempty"`
	FacetPriority         []string                `bson:"facetPriority,omitempty" json:"facetPriority,omitempty"`
	FailoverEnabled       *bool                   `bson:"failoverEnabled,omitempty" json:"failoverEnabled,omitempty"`
	FailbackWithinSession *bool                   `bson:"failbackWithinSession,omitempty" json:"failbackWithinSession,omitempty"`
	Facets                map[string]RuntimeFacet `bson:"facets,omitempty" json:"facets,omitempty"`
	Safety                *RuntimeSafetyPolicy    `bson:"safety,omitempty" json:"safety,omitempty"`
}

type RuntimeFacet struct {
	Enabled                *bool  `bson:"enabled,omitempty" json:"enabled,omitempty"`
	URL                    string `bson:"url,omitempty" json:"url,omitempty"`
	HealthCheckEnabled     *bool  `bson:"healthCheckEnabled,omitempty" json:"healthCheckEnabled,omitempty"`
	RequestTimeoutSeconds  *int   `bson:"requestTimeoutSeconds,omitempty" json:"requestTimeoutSeconds,omitempty"`
	StopEndsProvider       *bool  `bson:"stopEndsProvider,omitempty" json:"stopEndsProvider,omitempty"`
	AnonymousHeaderProfile string `bson:"anonymousHeaderProfile,omitempty" json:"anonymousHeaderProfile,omitempty"`
}

type RuntimeSafetyPolicy struct {
	ForbiddenRoutes       []string `bson:"forbiddenRoutes,omitempty" json:"forbiddenRoutes,omitempty"`
	RandomReqIDRequired   *bool    `bson:"randomReqIdRequired,omitempty" json:"randomReqIdRequired,omitempty"`
	RedactDocumentContent *bool    `bson:"redactDocumentContent,omitempty" json:"redactDocumentContent,omitempty"`
}

func (p *ServicePolicy) Normalize() {
	if p == nil {
		return
	}
	p.Notes = strings.TrimSpace(p.Notes)
	if p.Limits != nil {
		p.Limits.Normalize()
	}
	if p.Pricing != nil {
		p.Pricing.Normalize()
	}
	if p.Runtime != nil {
		p.Runtime.Normalize()
	}
}

func (p *ServicePolicy) Validate() error {
	if p == nil {
		return nil
	}
	p.Normalize()
	if p.Limits != nil {
		if err := p.Limits.Validate(); err != nil {
			return err
		}
	}
	if p.Pricing != nil {
		if err := p.Pricing.Validate(); err != nil {
			return err
		}
	}
	if p.Runtime != nil {
		if err := p.Runtime.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (l *ServicePolicyLimits) Normalize() {
	if l == nil {
		return
	}
	formats := make([]string, 0, len(l.AllowedFormats))
	for _, format := range l.AllowedFormats {
		normalized := strings.ToLower(strings.TrimSpace(format))
		if normalized == "" {
			continue
		}
		formats = append(formats, normalized)
	}
	l.AllowedFormats = formats
}

func (l *ServicePolicyLimits) Validate() error {
	if l == nil {
		return nil
	}
	if l.MaxUploadSizeMB != nil && *l.MaxUploadSizeMB <= 0 {
		return errors.New("limits.maxUploadSizeMB must be greater than 0")
	}
	if l.MaxPages != nil && *l.MaxPages <= 0 {
		return errors.New("limits.maxPages must be greater than 0")
	}
	if l.MaxFiles != nil && *l.MaxFiles <= 0 {
		return errors.New("limits.maxFiles must be greater than 0")
	}
	return nil
}

func (p *ServicePolicyPricing) Normalize() {
	if p == nil {
		return
	}
	p.Mode = strings.TrimSpace(strings.ToLower(p.Mode))
}

func (p *ServicePolicyPricing) Validate() error {
	if p == nil {
		return nil
	}
	if p.CreditsPerHit != nil && *p.CreditsPerHit < 0 {
		return errors.New("pricing.creditsPerHit cannot be negative")
	}
	if p.CreditsPerPage != nil && *p.CreditsPerPage < 0 {
		return errors.New("pricing.creditsPerPage cannot be negative")
	}
	if p.StartupCredits != nil && *p.StartupCredits < 0 {
		return errors.New("pricing.startupCredits cannot be negative")
	}
	if p.CreditsPerMinute != nil && *p.CreditsPerMinute < 0 {
		return errors.New("pricing.creditsPerMinute cannot be negative")
	}
	return nil
}

func (r *ServicePolicyRuntime) Normalize() {
	if r == nil {
		return
	}
	seen := map[string]bool{}
	priority := make([]string, 0, len(r.FacetPriority))
	for _, facet := range r.FacetPriority {
		facet = strings.TrimSpace(strings.ToLower(facet))
		if facet == "" || seen[facet] {
			continue
		}
		seen[facet] = true
		priority = append(priority, facet)
	}
	r.FacetPriority = priority
	normalized := map[string]RuntimeFacet{}
	for name, facet := range r.Facets {
		key := strings.TrimSpace(strings.ToLower(name))
		if key == "" {
			continue
		}
		facet.Normalize()
		normalized[key] = facet
	}
	if len(normalized) > 0 {
		r.Facets = normalized
	}
	if r.Safety != nil {
		r.Safety.Normalize()
	}
}

func (r *ServicePolicyRuntime) Validate() error {
	if r == nil {
		return nil
	}
	for _, facet := range r.FacetPriority {
		if facet != "direct_api" && facet != "gpu_pool" {
			return errors.New("runtime.facetPriority supports direct_api and gpu_pool")
		}
	}
	for name, facet := range r.Facets {
		if name != "direct_api" && name != "gpu_pool" {
			return errors.New("runtime.facets supports direct_api and gpu_pool")
		}
		if err := facet.Validate(); err != nil {
			return fmt.Errorf("runtime.facets.%s: %w", name, err)
		}
	}
	return nil
}

func (f *RuntimeFacet) Normalize() {
	if f == nil {
		return
	}
	f.URL = strings.TrimSpace(f.URL)
	f.AnonymousHeaderProfile = strings.TrimSpace(strings.ToLower(f.AnonymousHeaderProfile))
}

func (f RuntimeFacet) Validate() error {
	if f.RequestTimeoutSeconds != nil && *f.RequestTimeoutSeconds <= 0 {
		return errors.New("requestTimeoutSeconds must be greater than 0")
	}
	return nil
}

func (s *RuntimeSafetyPolicy) Normalize() {
	if s == nil {
		return
	}
	routes := make([]string, 0, len(s.ForbiddenRoutes))
	seen := map[string]bool{}
	for _, route := range s.ForbiddenRoutes {
		route = strings.TrimSpace(route)
		if route == "" || seen[route] {
			continue
		}
		seen[route] = true
		routes = append(routes, route)
	}
	s.ForbiddenRoutes = routes
}

func (p *ServicePolicy) HitCredits(defaultValue int) int {
	if p != nil && p.Pricing != nil && p.Pricing.CreditsPerHit != nil {
		return *p.Pricing.CreditsPerHit
	}
	return defaultValue
}

func (p *ServicePolicy) PageCredits(defaultValue int) int {
	if p != nil && p.Pricing != nil && p.Pricing.CreditsPerPage != nil {
		return *p.Pricing.CreditsPerPage
	}
	return defaultValue
}

func (p *ServicePolicy) Summary() string {
	if p == nil {
		return ""
	}
	parts := make([]string, 0, 4)
	if p.Limits != nil {
		if p.Limits.MaxUploadSizeMB != nil {
			parts = append(parts, fmt.Sprintf("max upload %dMB", *p.Limits.MaxUploadSizeMB))
		}
		if p.Limits.MaxPages != nil {
			parts = append(parts, fmt.Sprintf("max pages %d", *p.Limits.MaxPages))
		}
		if len(p.Limits.AllowedFormats) > 0 {
			parts = append(parts, fmt.Sprintf("formats %s", strings.Join(p.Limits.AllowedFormats, ", ")))
		}
	}
	if p.Pricing != nil {
		if p.Pricing.CreditsPerHit != nil {
			parts = append(parts, fmt.Sprintf("%d credits/hit", *p.Pricing.CreditsPerHit))
		}
		if p.Pricing.CreditsPerPage != nil {
			parts = append(parts, fmt.Sprintf("%d credits/page", *p.Pricing.CreditsPerPage))
		}
		if p.Pricing.StartupCredits != nil || p.Pricing.CreditsPerMinute != nil {
			startup := 0
			perMinute := 0
			if p.Pricing.StartupCredits != nil {
				startup = *p.Pricing.StartupCredits
			}
			if p.Pricing.CreditsPerMinute != nil {
				perMinute = *p.Pricing.CreditsPerMinute
			}
			parts = append(parts, fmt.Sprintf("session %d start + %d/min", startup, perMinute))
		}
	}
	if p.Notes != "" {
		parts = append(parts, p.Notes)
	}
	return strings.Join(parts, " · ")
}
