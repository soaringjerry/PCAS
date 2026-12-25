package ai

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/soaringjerry/PCAS/internal/memory"
)

var ErrVisionUnsupported = errors.New("这个通道不能看图")

// Image carries bytes, never an arbitrary remote URL or local filesystem path.
type Image struct {
	MediaType string
	Data      []byte
}

func (i Image) DataURL() string {
	return "data:" + i.MediaType + ";base64," + base64.StdEncoding.EncodeToString(i.Data)
}
func (p Provider) SupportsVision() bool {
	if p.Embedding || p.Transcription {
		return false
	}
	switch p.Protocol {
	case "openai", "responses", "anthropic", "siwc", "codex":
		return true
	}
	return false
}

// VisionProvider follows the explicit vision pin, then the background model
// (matching Tier-1 "图片 / 扫描件识图 · 自动（跟随后台整理）"), then configured order.
func (r *Registry) VisionProvider() (Provider, bool) {
	if r == nil {
		return Provider{}, false
	}
	settings, _ := r.readSettings()
	return r.resolveVisionProvider(settings, routingPolicyFromSettings(settings), r.providersFromSettings(settings))
}

func (r *Registry) resolveVisionProvider(settings connectionFile, policy RoutingPolicy, providers []Provider) (Provider, bool) {
	find := func(id string) (Provider, bool) {
		for _, p := range providers {
			if p.ID == id {
				return p, true
			}
		}
		return Provider{}, false
	}
	if id := strings.TrimSpace(policy.VisionProvider); id != "" && id != "auto" {
		if p, ok := find(id); ok && p.SupportsVision() && r.providerAvailable(p) {
			return p, true
		}
	}
	if settings.Routing != nil {
		if bg := r.selectFromSnapshot(policy, providers, SelectionRequest{Role: "background", RequireVision: true}); bg.ProviderID != "" {
			if p, ok := find(bg.ProviderID); ok && p.SupportsVision() && r.providerAvailable(p) {
				return p, true
			}
		}
	}
	if extID := strings.TrimSpace(r.ExtractionID()); extID != "" {
		if p, ok := find(extID); ok && p.SupportsVision() && r.providerAvailable(p) {
			return p, true
		}
	}
	for _, p := range providers {
		if p.SupportsVision() && r.providerAvailable(p) {
			return p, true
		}
	}
	return Provider{}, false
}

// ReserveVision conservatively counts the encoded payload along with framing.
func (p Provider) ReserveVision(prompt string, image Image) float64 {
	return p.Reserve(prompt + image.DataURL())
}

type visionProviderKey struct{}

// WithVisionProvider pins the destination checked before budget reservation.
func WithVisionProvider(ctx context.Context, p Provider) context.Context {
	return context.WithValue(ctx, visionProviderKey{}, p)
}

func (r *Registry) Vision(ctx context.Context, id, instruction string, image Image) (Result, error) {
	p, ok := ctx.Value(visionProviderKey{}).(Provider)
	if !ok {
		p, ok = r.Get(id)
	}
	if !ok || p.ID != id || !p.SupportsVision() {
		return Result{}, ErrVisionUnsupported
	}
	if !r.providerAvailable(p) {
		return Result{}, memory.ErrUnavailable
	}
	if len(image.Data) == 0 || len(image.Data) > 20<<20 {
		return Result{}, memory.ErrInvalid
	}
	switch image.MediaType {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
	default:
		return Result{}, ErrVisionUnsupported
	}
	return r.generateProvider(ctx, p, "", instruction, &image)
}
func visionContent(prompt string, image Image, responses bool) []any {
	textType, imageType := "text", "image_url"
	if responses {
		textType, imageType = "input_text", "input_image"
	}
	im := map[string]any{"type": imageType, "image_url": map[string]string{"url": image.DataURL()}}
	if responses {
		im["image_url"] = image.DataURL()
	}
	return []any{map[string]string{"type": textType, "text": prompt}, im}
}
