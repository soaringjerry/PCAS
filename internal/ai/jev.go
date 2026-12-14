package ai

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
)

// JEVRoute contains no endpoint or credentials. A dedicated provider stays
// outside the automatic pool even when the canary percentage is zero.
type JEVRoute struct {
	Provider, Model string
	Canary          bool
}

func (r *Registry) validateJEV() error {
	c := r.Config
	if c.JEVCanaryPercent < 0 || c.JEVCanaryPercent > 100 || c.JEVCanaryPercent > 0 && c.JEVShadowProvider == "" {
		return fmt.Errorf("jevCanaryPercent requires a JEV provider and a percentage from 0 through 100")
	}
	if c.JEVShadowProvider != "" {
		if _, ok := r.JEVProvider(); !ok {
			return fmt.Errorf("jevShadowProvider must name a dedicated free local OpenAI-compatible text provider")
		}
	}
	return nil
}

// JEVProvider uses only the static, validated models.json entry. A mutable
// pool entry with the same ID cannot redirect private review inputs.
func (r *Registry) JEVProvider() (Provider, bool) {
	if r != nil && r.Config.JEVShadowProvider != "" {
		for _, p := range r.Config.Providers {
			if p.ID == r.Config.JEVShadowProvider && p.ID != "auto" && p.ID != r.Config.Extraction && p.Local && p.Protocol == "openai" && !p.Embedding && !p.Transcription && p.CostMode == "free" && p.InputPerMillion == 0 && p.OutputPerMillion == 0 {
				return p, true
			}
		}
	}
	return Provider{}, false
}

func (r *Registry) JEVRoute(turn string) JEVRoute {
	p, ok := r.JEVProvider()
	if !ok || p.Disabled {
		return JEVRoute{}
	}
	digest := sha256.Sum256([]byte(turn))
	bucket := int(binary.BigEndian.Uint64(digest[:8]) % 100)
	return JEVRoute{Provider: p.ID, Model: p.Model, Canary: turn != "" && bucket < r.Config.JEVCanaryPercent}
}
