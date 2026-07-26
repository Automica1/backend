package services

import (
	"context"
	"testing"

	"chi-mongo-backend/internal/config"
	"chi-mongo-backend/internal/models"
)

func TestSessionCreditBreakdown(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		sess        *models.GPUPoolSession
		wantBooked  int
		wantDebited int
		wantGpuTime int
	}{
		{
			name:       "reconnect — startup booked not debited again",
			sess:       &models.GPUPoolSession{CreditsStartupCharged: 20, CreditsCharged: 4},
			wantBooked: 20, wantDebited: 0, wantGpuTime: 4,
		},
		{
			name:       "fresh start with meter",
			sess:       &models.GPUPoolSession{CreditsStartupCharged: 20, CreditsCharged: 24},
			wantBooked: 20, wantDebited: 20, wantGpuTime: 4,
		},
		{
			name:       "startup only",
			sess:       &models.GPUPoolSession{CreditsStartupCharged: 20, CreditsCharged: 20},
			wantBooked: 20, wantDebited: 20, wantGpuTime: 0,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			booked, debited, gpuTime := sessionCreditBreakdown(tc.sess)
			if booked != tc.wantBooked || debited != tc.wantDebited || gpuTime != tc.wantGpuTime {
				t.Fatalf("sessionCreditBreakdown() = (%d,%d,%d), want (%d,%d,%d)",
					booked, debited, gpuTime, tc.wantBooked, tc.wantDebited, tc.wantGpuTime)
			}
		})
	}
}

func TestGPUPoolBillingUsesServicePolicyPricing(t *testing.T) {
	startupCredits := 11
	creditsPerMinute := 3
	svc := &gpuPoolService{
		cfg: &config.Config{},
		betaSvc: &gpuPoolBillingBetaService{
			service: &models.BetaService{
				ServiceName: models.OCRServiceName,
				ServicePolicy: &models.ServicePolicy{
					Pricing: &models.ServicePolicyPricing{
						StartupCredits:   &startupCredits,
						CreditsPerMinute: &creditsPerMinute,
					},
				},
			},
		},
	}

	if got := svc.startupCreditsFor(context.Background(), models.OCRGPUServiceTag); got != 11 {
		t.Fatalf("startupCreditsFor() = %d, want 11", got)
	}
	if got := svc.creditsPerMinuteFor(context.Background(), models.OCRGPUServiceTag); got != 3 {
		t.Fatalf("creditsPerMinuteFor() = %d, want 3", got)
	}
	if got := svc.minStartCreditsFor(context.Background(), models.OCRGPUServiceTag); got != 11 {
		t.Fatalf("minStartCreditsFor() = %d, want 11", got)
	}
}

type gpuPoolBillingBetaService struct {
	service *models.BetaService
}

func (s *gpuPoolBillingBetaService) Create(ctx context.Context, req *models.CreateBetaServiceRequest) (*models.BetaService, error) {
	return nil, nil
}

func (s *gpuPoolBillingBetaService) GetByTag(ctx context.Context, tag string) (*models.BetaService, error) {
	return nil, nil
}

func (s *gpuPoolBillingBetaService) GetActiveByServiceName(ctx context.Context, serviceName string) (*models.BetaService, error) {
	if s.service != nil && s.service.ServiceName == serviceName {
		return s.service, nil
	}
	return nil, nil
}

func (s *gpuPoolBillingBetaService) GetActiveByTag(ctx context.Context, tag string) (*models.BetaService, error) {
	return nil, nil
}

func (s *gpuPoolBillingBetaService) List(ctx context.Context, serviceName string, activeOnly bool) ([]*models.BetaService, error) {
	return nil, nil
}

func (s *gpuPoolBillingBetaService) Update(ctx context.Context, tag string, req *models.UpdateBetaServiceRequest) (*models.BetaService, error) {
	return nil, nil
}
