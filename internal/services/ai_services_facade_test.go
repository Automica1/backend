package services

import (
	"context"
	"testing"
	"time"

	"chi-mongo-backend/internal/models"
)

type fakeFacadeAdmin struct {
	actions []models.AdminAuditLog
}

func (f *fakeFacadeAdmin) RecordAction(ctx context.Context, log *models.AdminAuditLog) error {
	f.actions = append(f.actions, *log)
	return nil
}

func (f *fakeFacadeAdmin) GetRecentAuditLogs(ctx context.Context, limit int) (*models.AdminAuditLogListResponse, error) {
	return nil, nil
}
func (f *fakeFacadeAdmin) GetLogs(ctx context.Context, query models.AdminLogQuery) (*models.AdminLogListResponse, error) {
	return nil, nil
}
func (f *fakeFacadeAdmin) Search(ctx context.Context, query string) (*models.AdminSearchResponse, error) {
	return nil, nil
}
func (f *fakeFacadeAdmin) GetSummary(ctx context.Context) (*models.AdminSummaryResponse, error) {
	return nil, nil
}

type fakePoolGetter struct {
	pool *models.GPUPool
}

func (f *fakePoolGetter) GetByServiceTag(ctx context.Context, serviceTag string) (*models.GPUPool, error) {
	return f.pool, nil
}

func TestAIServicesFacadeDestroyRequiresConfirm(t *testing.T) {
	admin := &fakeFacadeAdmin{}
	facade := &aiServicesFacade{
		resolver:    NewAISaaSIdentityResolver(),
		admin:       admin,
		gpuPoolRepo: &fakePoolGetter{pool: &models.GPUPool{ServiceTag: "ocr-gpu", RefCount: 0}},
	}
	_, err := facade.RuntimeAction(context.Background(), "admin@automica.ai", "ocr", AIServicesRuntimeActionRequest{
		Action: "destroy",
	})
	if err == nil {
		t.Fatal("expected confirm error")
	}
	if len(admin.actions) != 0 {
		t.Fatalf("expected no audit on validation failure, got %d", len(admin.actions))
	}
}

func TestAIServicesFacadeDestroyBlockedWithActiveSessions(t *testing.T) {
	admin := &fakeFacadeAdmin{}
	facade := &aiServicesFacade{
		resolver: NewAISaaSIdentityResolver(),
		admin:    admin,
		gpuPoolRepo: &fakePoolGetter{pool: &models.GPUPool{
			ServiceTag: "ocr-gpu",
			RefCount:   1,
			Sessions:   []models.GPUPoolSession{{UserID: "u1"}},
		}},
	}
	_, err := facade.RuntimeAction(context.Background(), "admin@automica.ai", "ocr", AIServicesRuntimeActionRequest{
		Action:  "destroy",
		Confirm: "DESTROY",
	})
	if err == nil {
		t.Fatal("expected active session conflict")
	}
	if len(admin.actions) != 1 || admin.actions[0].Outcome != "error" {
		t.Fatalf("expected error audit, got %+v", admin.actions)
	}
}

func TestAIServicesFacadeUnknownAPIID(t *testing.T) {
	facade := &aiServicesFacade{resolver: NewAISaaSIdentityResolver()}
	_, _, err := facade.resolveSingleBetaTag("not-a-real-api")
	if err == nil {
		t.Fatal("expected unknown apiId error")
	}
}

func TestAIServicesFacadeResolveOCRBetaTag(t *testing.T) {
	facade := &aiServicesFacade{resolver: NewAISaaSIdentityResolver()}
	def, tag, err := facade.resolveSingleBetaTag("ocr")
	if err != nil {
		t.Fatal(err)
	}
	if def.APIID != "ocr" {
		t.Fatalf("apiId=%s", def.APIID)
	}
	if tag != "ocr-gpu" {
		t.Fatalf("tag=%s", tag)
	}
}

type fakeProvisionSvc struct {
	persisted *models.GPUProvisionConfig
	upserted  *models.GPUProvisionConfig
}

func (f *fakeProvisionSvc) GetOrDefault(ctx context.Context, serviceTag string) (*models.GPUProvisionConfig, error) {
	if f.persisted != nil {
		return f.persisted, nil
	}
	return models.DefaultGPUProvisionConfig(serviceTag, "sign_verify_vlm_gpu"), nil
}
func (f *fakeProvisionSvc) GetPersisted(ctx context.Context, serviceTag string) (*models.GPUProvisionConfig, error) {
	return f.persisted, nil
}
func (f *fakeProvisionSvc) Upsert(ctx context.Context, cfg *models.GPUProvisionConfig) (*models.GPUProvisionConfig, error) {
	f.upserted = cfg
	return cfg, nil
}
func (f *fakeProvisionSvc) Validate(cfg *models.GPUProvisionConfig) error { return nil }
func (f *fakeProvisionSvc) WorkerEnv(cfg *models.GPUProvisionConfig) []string {
	return nil
}
func (f *fakeProvisionSvc) EffectiveSummary(cfg *models.GPUProvisionConfig) string { return "" }

func TestUpdateProvisionAllowsFirstSaveWithoutPersistedDoc(t *testing.T) {
	prov := &fakeProvisionSvc{}
	facade := &aiServicesFacade{
		resolver:  NewAISaaSIdentityResolver(),
		admin:     &fakeFacadeAdmin{},
		provision: prov,
	}
	stale := time.Now().UTC().Add(-time.Minute)
	cfg := models.DefaultGPUProvisionConfig("vlm-gpu", "sign_verify_vlm_gpu")
	_, err := facade.UpdateProvision(context.Background(), "admin@automica.ai", "signature-verification", "vlm-gpu", cfg, &stale)
	if err != nil {
		t.Fatalf("first save must not 409 against in-memory defaults: %v", err)
	}
	if prov.upserted == nil {
		t.Fatal("expected upsert")
	}
}

func TestUpdateProvisionConflictWhenPersistedMoved(t *testing.T) {
	stored := models.DefaultGPUProvisionConfig("vlm-gpu", "sign_verify_vlm_gpu")
	stored.UpdatedAt = time.Now().UTC().Truncate(time.Millisecond)
	prov := &fakeProvisionSvc{persisted: stored}
	facade := &aiServicesFacade{
		resolver:  NewAISaaSIdentityResolver(),
		admin:     &fakeFacadeAdmin{},
		provision: prov,
	}
	stale := stored.UpdatedAt.Add(-time.Second)
	cfg := *stored
	_, err := facade.UpdateProvision(context.Background(), "admin@automica.ai", "signature-verification", "vlm-gpu", &cfg, &stale)
	if err == nil {
		t.Fatal("expected conflict")
	}
}

func TestProvisionRevisionEqualTruncatesMillis(t *testing.T) {
	base := time.Date(2026, 7, 19, 12, 0, 0, 123456789, time.UTC)
	client := time.Date(2026, 7, 19, 12, 0, 0, 123000000, time.UTC)
	if !provisionRevisionEqual(base, client) {
		t.Fatal("expected millisecond truncation equality")
	}
}
