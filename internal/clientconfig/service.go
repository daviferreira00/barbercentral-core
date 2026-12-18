package clientconfig

import (
	"context"
	"errors"
	"strings"
)

type ConfigService interface {
	GetByClientID(ctx context.Context, clientID string) (*ClientConfig, error)
	Update(ctx context.Context, clientID string, req UpdateConfigRequest) (*ClientConfig, error)
	// CurrentAsRequest devolve a configuração atual (ou a padrão) no formato de
	// UpdateConfigRequest. O handler decodifica o corpo do PUT por cima dela, assim
	// campos que o front não enviar mantêm o valor salvo em vez de virarem zero.
	CurrentAsRequest(ctx context.Context, clientID string) (UpdateConfigRequest, error)
	GetBySlug(ctx context.Context, slug string) (*PublicClientData, error)
	UpdateLogo(ctx context.Context, clientID, logoURL string) error
	UpdateLogoCentral(ctx context.Context, clientID, logoURL string) error
	// GetBrandingByClientID monta o mesmo formato de GetBySlug (config + nome/slug
	// da barbearia), mas resolvendo o client_id pela SESSÃO autenticada em vez do
	// slug na URL — usado pelo layout autenticado agora que não há mais subdomínio.
	GetBrandingByClientID(ctx context.Context, clientID string) (*PublicClientData, error)
}

type configService struct {
	repo ConfigRepository
}

func NewConfigService(repo ConfigRepository) ConfigService {
	return &configService{repo: repo}
}

func cleanUploadURL(url *string) *string {
	if url == nil {
		return nil
	}
	val := *url
	if idx := strings.Index(val, "/uploads/"); idx != -1 {
		val = val[idx:]
	}
	return &val
}

func cleanUploadURLString(url string) string {
	if idx := strings.Index(url, "/uploads/"); idx != -1 {
		return url[idx:]
	}
	return url
}

func (s *configService) GetByClientID(ctx context.Context, clientID string) (*ClientConfig, error) {
	return s.repo.GetByClientID(ctx, clientID)
}

func (s *configService) Update(ctx context.Context, clientID string, req UpdateConfigRequest) (*ClientConfig, error) {
	cfg := &ClientConfig{
		ClientID:                 clientID,
		LogoURL:                  cleanUploadURL(req.LogoURL),
		LogoCentral:              cleanUploadURL(req.LogoCentral),
		ColorPrimary:             req.ColorPrimary,
		ColorSecondary:           req.ColorSecondary,
		ColorButton:              req.ColorButton,
		BackgroundType:           req.BackgroundType,
		FontFamily:               req.FontFamily,
		Address:                  req.Address,
		Neighborhood:             req.Neighborhood,
		City:                     req.City,
		State:                    req.State,
		Phone:                    req.Phone,
		WhatsApp:                 req.WhatsApp,
		Instagram:                req.Instagram,
		Timezone:                 req.Timezone,
		CancellationPolicyHours: req.CancellationPolicyHours,
		BookingRequiresLogin:    req.BookingRequiresLogin,
		MinAdvanceHours:         req.MinAdvanceHours,
		MaxAdvanceDays:          req.MaxAdvanceDays,
		IntervalBetweenMinutes:  req.IntervalBetweenMinutes,
		Active:                   1,
		KDSPin:                   req.KDSPin,
		BlockLunchEnabled:        req.BlockLunchEnabled,
		BlockLunchStart:          req.BlockLunchStart,
		BlockLunchEnd:            req.BlockLunchEnd,
		WhatsAppVerificationEnabled: req.WhatsAppVerificationEnabled,
	}

	if cfg.ColorPrimary == "" {
		cfg.ColorPrimary = "#1a1a1a"
	}
	if cfg.ColorSecondary == "" {
		cfg.ColorSecondary = "#c9a84c"
	}
	if cfg.FontFamily == "" {
		cfg.FontFamily = "Inter"
	}
	if cfg.Timezone == "" {
		cfg.Timezone = "America/Sao_Paulo"
	}
	// Janela de 0 dias impede qualquer agendamento futuro; nunca é um valor válido.
	if cfg.MaxAdvanceDays <= 0 {
		cfg.MaxAdvanceDays = DefaultMaxAdvanceDays
	}

	err := s.repo.Update(ctx, cfg)
	if err != nil {
		return nil, err
	}

	return cfg, nil
}

func (s *configService) GetBySlug(ctx context.Context, slug string) (*PublicClientData, error) {
	return s.repo.GetBySlug(ctx, slug)
}

func (s *configService) UpdateLogo(ctx context.Context, clientID, logoURL string) error {
	return s.repo.UpdateLogo(ctx, clientID, cleanUploadURLString(logoURL))
}

func (s *configService) UpdateLogoCentral(ctx context.Context, clientID, logoURL string) error {
	return s.repo.UpdateLogoCentral(ctx, clientID, cleanUploadURLString(logoURL))
}

func (s *configService) GetBrandingByClientID(ctx context.Context, clientID string) (*PublicClientData, error) {
	cfg, err := s.repo.GetByClientID(ctx, clientID)
	if err != nil {
		if errors.Is(err, ErrConfigNotFound) {
			cfg = &ClientConfig{
				ClientID:                clientID,
				ColorPrimary:            "#1a1a1a",
				ColorSecondary:          "#c9a84c",
				FontFamily:              "Inter",
				Timezone:                "America/Sao_Paulo",
				CancellationPolicyHours: 2,
				MinAdvanceHours:         1,
				MaxAdvanceDays:          30,
				Active:                  1,
			}
		} else {
			return nil, err
		}
	}

	if cfg.ColorPrimary == "" {
		cfg.ColorPrimary = "#1a1a1a"
	}
	if cfg.ColorSecondary == "" {
		cfg.ColorSecondary = "#c9a84c"
	}

	name, err := s.repo.GetClientName(ctx, clientID)
	if err != nil {
		return nil, err
	}
	slug, err := s.repo.GetClientSlug(ctx, clientID)
	if err != nil {
		return nil, err
	}

	return &PublicClientData{
		ClientConfig: *cfg,
		ClientName:   name,
		ClientSlug:   slug,
	}, nil
}

// DefaultMaxAdvanceDays é a janela padrão de agendamento (ver migration 000019).
const DefaultMaxAdvanceDays = 60

func (s *configService) CurrentAsRequest(ctx context.Context, clientID string) (UpdateConfigRequest, error) {
	cfg, err := s.repo.GetByClientID(ctx, clientID)
	if err != nil {
		if !errors.Is(err, ErrConfigNotFound) {
			return UpdateConfigRequest{}, err
		}
		return UpdateConfigRequest{
			Timezone:                "America/Sao_Paulo",
			CancellationPolicyHours: 2,
			MinAdvanceHours:         1,
			MaxAdvanceDays:          DefaultMaxAdvanceDays,
			BlockLunchStart:         "12:00:00",
			BlockLunchEnd:           "13:00:00",
		}, nil
	}
	return UpdateConfigRequest{
		LogoURL:                     cfg.LogoURL,
		LogoCentral:                 cfg.LogoCentral,
		ColorPrimary:                cfg.ColorPrimary,
		ColorSecondary:              cfg.ColorSecondary,
		ColorButton:                 cfg.ColorButton,
		BackgroundType:              cfg.BackgroundType,
		FontFamily:                  cfg.FontFamily,
		Address:                     cfg.Address,
		Neighborhood:                cfg.Neighborhood,
		City:                        cfg.City,
		State:                       cfg.State,
		Phone:                       cfg.Phone,
		WhatsApp:                    cfg.WhatsApp,
		Instagram:                   cfg.Instagram,
		Timezone:                    cfg.Timezone,
		CancellationPolicyHours:     cfg.CancellationPolicyHours,
		BookingRequiresLogin:        cfg.BookingRequiresLogin,
		MinAdvanceHours:             cfg.MinAdvanceHours,
		MaxAdvanceDays:              cfg.MaxAdvanceDays,
		IntervalBetweenMinutes:      cfg.IntervalBetweenMinutes,
		KDSPin:                      cfg.KDSPin,
		BlockLunchEnabled:           cfg.BlockLunchEnabled,
		BlockLunchStart:             cfg.BlockLunchStart,
		BlockLunchEnd:               cfg.BlockLunchEnd,
		WhatsAppVerificationEnabled: cfg.WhatsAppVerificationEnabled,
	}, nil
}
