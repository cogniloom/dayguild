//go:build !linux

package guild

const resourceScope = "Resource metrics require Linux."

type resourceSampler struct{}

func (*resourceSampler) sample(string) (any, any, any) { return nil, nil, nil }
