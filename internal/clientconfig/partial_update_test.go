package clientconfig

import (
	"context"
	"encoding/json"
	"testing"
)

type stubRepo struct {
	ConfigRepository
	cfg   *ClientConfig
	saved *ClientConfig
}

func (r *stubRepo) GetByClientID(ctx context.Context, clientID string) (*ClientConfig, error) {
	if r.cfg == nil {
		return nil, ErrConfigNotFound
	}
	c := *r.cfg
	return &c, nil
}

func (r *stubRepo) Update(ctx context.Context, cfg *ClientConfig) error {
	r.saved = cfg
	return nil
}

// O assistente de onboarding envia só telefone/WhatsApp: o resto não pode virar zero.
func TestPartialUpdateKeepsBookingWindow(t *testing.T) {
	repo := &stubRepo{cfg: &ClientConfig{
		ClientID: "c1", ColorPrimary: "#000", Timezone: "America/Sao_Paulo",
		CancellationPolicyHours: 3, MinAdvanceHours: 2, MaxAdvanceDays: 45, IntervalBetweenMinutes: 10,
	}}
	svc := NewConfigService(repo)

	req, err := svc.CurrentAsRequest(context.Background(), "c1")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"phone":"11999998888","whatsapp":"11999998888"}`), &req); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(context.Background(), "c1", req); err != nil {
		t.Fatal(err)
	}

	got := repo.saved
	if got.MaxAdvanceDays != 45 || got.MinAdvanceHours != 2 || got.CancellationPolicyHours != 3 || got.IntervalBetweenMinutes != 10 || got.ColorPrimary != "#000" {
		t.Fatalf("campos não enviados foram alterados: %+v", got)
	}
	if got.Phone == nil || *got.Phone != "11999998888" {
		t.Fatalf("telefone não foi atualizado: %v", got.Phone)
	}
}

func TestPartialUpdateWithoutConfigUsesDefaults(t *testing.T) {
	repo := &stubRepo{}
	svc := NewConfigService(repo)
	req, _ := svc.CurrentAsRequest(context.Background(), "c1")
	_ = json.Unmarshal([]byte(`{"phone":"11"}`), &req)
	_, _ = svc.Update(context.Background(), "c1", req)
	if repo.saved.MaxAdvanceDays != DefaultMaxAdvanceDays || repo.saved.MinAdvanceHours != 1 {
		t.Fatalf("padrões não aplicados: %+v", repo.saved)
	}
}

func TestUpdateNeverSavesZeroBookingWindow(t *testing.T) {
	repo := &stubRepo{}
	_, _ = NewConfigService(repo).Update(context.Background(), "c1", UpdateConfigRequest{MaxAdvanceDays: 0})
	if repo.saved.MaxAdvanceDays != DefaultMaxAdvanceDays {
		t.Fatalf("max_advance_days = %d", repo.saved.MaxAdvanceDays)
	}
}
