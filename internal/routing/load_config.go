package routing

import (
	"fmt"
	"net/netip"

	"github.com/ZelleoO/RouteWeaver/internal/config"
)

// LoadPolicy loads the validated YAML policy and all local override lists.
func LoadPolicy(root, configPath string) (Policy, config.PolicyFile, error) {
	configuration, err := config.LoadPolicyFile(configPath)
	if err != nil {
		return Policy{}, config.PolicyFile{}, err
	}
	policy, err := LoadOverrides(root)
	if err != nil {
		return Policy{}, config.PolicyFile{}, err
	}
	private, err := parseConfiguredPrivate(configuration.Private)
	if err != nil {
		return Policy{}, config.PolicyFile{}, err
	}
	policy.PrivatePrefixes = append(policy.PrivatePrefixes, private...)
	policy.PrivateAction = Action(configuration.Policy.PrivateAction)
	return policy, configuration, nil
}

func parseConfiguredPrivate(networks config.PrivateNetworks) ([]netip.Prefix, error) {
	values := append(append([]string{}, networks.IPv4...), networks.IPv6...)
	prefixes := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return nil, fmt.Errorf("invalid configured private network %q: %w", value, err)
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}
