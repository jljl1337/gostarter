package queue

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
	return "queue"
}

func (c *Controller) Start(ctx context.Context) error {
	return c.service.start(ctx)
}

func (c *Controller) Stop(ctx context.Context) error {
	return c.service.stop(ctx)
}
