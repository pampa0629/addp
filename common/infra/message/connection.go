// Package message binds platform message streams to the selected Kafka protocol broker.
package message

import (
	"fmt"
	"os"
	"strings"

	commonConfig "github.com/addp/common/config"
	engineplugin "github.com/addp/common/engine/plugin"
)

type Connection struct {
	Provider, BootstrapServers, Username, Password string
	SecurityProtocol, SASLMechanism, TLSCACertFile string
	TLSInsecure                                    bool
}

func FromEnvironment(username, password string) Connection {
	return Connection{
		Provider:         commonConfig.GetEnv("ADDP_INFRA_MESSAGE_PROVIDER", "redpanda"),
		BootstrapServers: commonConfig.GetEnv("INFRA_KAFKA_BOOTSTRAP_SERVERS", "localhost:19092"),
		Username:         username,
		Password:         password,
		SecurityProtocol: commonConfig.GetEnv("INFRA_KAFKA_SECURITY_PROTOCOL", "sasl_plaintext"),
		SASLMechanism:    commonConfig.GetEnv("INFRA_KAFKA_SASL_MECHANISM", "scram-sha-256"),
		TLSCACertFile:    commonConfig.GetEnv("INFRA_KAFKA_TLS_CA_CERT_FILE", ""),
		TLSInsecure:      commonConfig.GetEnvBool("INFRA_KAFKA_TLS_INSECURE_SKIP_VERIFY", false),
	}
}

func (c Connection) ClientInfo(clientID string) (engineplugin.ConnectionInfo, error) {
	switch c.Provider {
	case "", "redpanda", "kafka":
	default:
		return nil, fmt.Errorf("unsupported platform message provider %q", c.Provider)
	}
	if strings.TrimSpace(c.BootstrapServers) == "" {
		return nil, fmt.Errorf("Infra Kafka bootstrap servers are required")
	}
	protocol := strings.ToLower(strings.TrimSpace(c.SecurityProtocol))
	if protocol == "" {
		protocol = "sasl_plaintext"
	}
	if protocol != "plaintext" && protocol != "ssl" && protocol != "sasl_plaintext" && protocol != "sasl_ssl" {
		return nil, fmt.Errorf("unsupported Infra Kafka security protocol %q", protocol)
	}
	info := engineplugin.ConnectionInfo{
		"bootstrap_servers": c.BootstrapServers,
		"security_protocol": protocol,
		"client_id":         clientID,
	}
	if protocol == "sasl_plaintext" || protocol == "sasl_ssl" {
		if strings.TrimSpace(c.Username) == "" || c.Password == "" {
			return nil, fmt.Errorf("Infra Kafka SASL username and password are required")
		}
		info["username"] = strings.TrimSpace(c.Username)
		info["password"] = c.Password
		mechanism := strings.ToLower(strings.TrimSpace(c.SASLMechanism))
		if mechanism == "" {
			mechanism = "scram-sha-256"
		}
		if mechanism != "scram-sha-256" {
			return nil, fmt.Errorf("Infra Kafka SASL mechanism must be scram-sha-256, got %q", mechanism)
		}
		info["sasl_mechanism"] = mechanism
	}
	if protocol == "ssl" || protocol == "sasl_ssl" {
		if strings.TrimSpace(c.TLSCACertFile) != "" {
			pem, err := os.ReadFile(c.TLSCACertFile)
			if err != nil {
				return nil, fmt.Errorf("read Infra Kafka CA certificate: %w", err)
			}
			info["tls_ca_cert"] = string(pem)
		}
		info["tls_insecure_skip_verify"] = c.TLSInsecure
	}
	return info, nil
}
