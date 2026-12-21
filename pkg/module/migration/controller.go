package migration

import "context"

type Controller struct {
	service *Service
}

func NewController(service *Service) *Controller {
	return &Controller{
		service: service,
	}
}

func (c *Controller) Name() string {
	return "migration"
}

func (c *Controller) Start(ctx context.Context) error {
	return c.service.migrateAll(ctx)
}

func (c *Controller) Stop(ctx context.Context) error {
	return nil
}
