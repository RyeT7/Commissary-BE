package channel

import (
	"context"

	"commissary/internal/application/port"
	"commissary/internal/domain/account"
)

type Service struct {
	channels port.ChannelRepository
	engage   port.EngagementRepository
}

func NewService(channels port.ChannelRepository, engage port.EngagementRepository) *Service {
	return &Service{channels: channels, engage: engage}
}

func (s *Service) Get(ctx context.Context, id account.ChannelID) (*account.Channel, error) {
	return s.channels.FindByID(ctx, id)
}

func (s *Service) GetByUser(ctx context.Context, userID account.UserID) (*account.Channel, error) {
	return s.channels.FindByUserID(ctx, userID)
}

func (s *Service) Subscribe(ctx context.Context, userID account.UserID, id account.ChannelID, on bool) (int64, error) {
	if _, err := s.channels.FindByID(ctx, id); err != nil {
		return 0, err
	}
	if on {
		return s.engage.Subscribe(ctx, userID, id)
	}
	return s.engage.Unsubscribe(ctx, userID, id)
}

func (s *Service) IsSubscribed(ctx context.Context, userID account.UserID, id account.ChannelID) bool {
	if userID == "" {
		return false
	}
	subscribed, err := s.engage.IsSubscribed(ctx, userID, id)
	return err == nil && subscribed
}
