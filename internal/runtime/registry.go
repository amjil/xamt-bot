package runtime

import "errors"

var ErrUnknownHandler = errors.New("unknown_handler")

type Registry struct {
	handlers map[string]Handler
}

func NewRegistry(handlers map[string]Handler) *Registry {
	cp := make(map[string]Handler, len(handlers))
	for k, v := range handlers {
		cp[k] = v
	}
	return &Registry{handlers: cp}
}

func (r *Registry) Fetch(key string) (Handler, error) {
	h, ok := r.handlers[key]
	if !ok {
		return nil, ErrUnknownHandler
	}
	return h, nil
}
