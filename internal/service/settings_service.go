package service

import (
	"fmt"
	"strings"

	"github.com/troublesis/rent/config"
	"github.com/troublesis/rent/internal/model"
	"github.com/troublesis/rent/internal/repository"
)

const (
	SettingLandlordName  = "landlord_name"
	SettingLandlordPhone = "landlord_phone"
	SettingICPNumber     = "icp_number"
	SettingPoliceNumber  = "police_number"
)

type Settings struct {
	LandlordName  string
	LandlordPhone string
	ICPNumber     string
	PoliceNumber  string
}

// PoliceCode returns the digits of the police filing number, used to build the
// official query link (https://beian.mps.gov.cn/#/query/webSearch?code=...).
func (s Settings) PoliceCode() string {
	match := policePattern.FindStringSubmatch(s.PoliceNumber)
	if len(match) < 2 {
		return ""
	}
	return match[1]
}

type SettingsService struct {
	cfg          config.Config
	settingsRepo *repository.SettingsRepository
	pushRepo     *repository.PushRepository
}

func NewSettingsService(cfg config.Config, settingsRepo *repository.SettingsRepository, pushRepo *repository.PushRepository) *SettingsService {
	return &SettingsService{cfg: cfg, settingsRepo: settingsRepo, pushRepo: pushRepo}
}

func (s *SettingsService) GetSettings() (Settings, error) {
	settings, err := s.settingsRepo.All()
	if err != nil {
		return Settings{}, err
	}
	return Settings{
		LandlordName:  valueOrDefault(settings[SettingLandlordName], s.cfg.LandlordName),
		LandlordPhone: valueOrDefault(settings[SettingLandlordPhone], s.cfg.LandlordPhone),
		ICPNumber:     valueOrDefault(settings[SettingICPNumber], s.cfg.ICPNumber),
		PoliceNumber:  valueOrDefault(settings[SettingPoliceNumber], s.cfg.PoliceNumber),
	}, nil
}

func (s *SettingsService) UpdateSettings(settings Settings) error {
	landlordName := strings.TrimSpace(settings.LandlordName)
	if landlordName == "" {
		return fmt.Errorf("房东姓名不能为空")
	}
	landlordPhone, err := validatePhone(settings.LandlordPhone, true, "联系电话")
	if err != nil {
		return err
	}
	icpNumber, err := validateICPNumber(settings.ICPNumber)
	if err != nil {
		return err
	}
	policeNumber, err := validatePoliceNumber(settings.PoliceNumber)
	if err != nil {
		return err
	}
	values := []struct{ key, value string }{
		{SettingLandlordName, landlordName},
		{SettingLandlordPhone, landlordPhone},
		{SettingICPNumber, icpNumber},
		{SettingPoliceNumber, policeNumber},
	}
	for _, item := range values {
		if err := s.settingsRepo.Set(item.key, item.value); err != nil {
			return err
		}
	}
	return nil
}

func (s *SettingsService) GetPushConfig() (*model.PushConfig, error) {
	return s.pushRepo.GetConfigOrCreate()
}

func (s *SettingsService) GetPushTemplate() (*model.PushTemplate, error) {
	return s.pushRepo.GetTemplateOrCreate()
}

func valueOrDefault(value string, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
