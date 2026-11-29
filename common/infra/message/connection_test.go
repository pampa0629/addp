package message

import (
	"reflect"
	"testing"
)

func TestPlatformBrokerSelection(t *testing.T) {
	t.Setenv("INFRA_KAFKA_BOOTSTRAP_SERVERS", "platform-broker:29092")
	t.Setenv("INFRA_KAFKA_SECURITY_PROTOCOL", "sasl_plaintext")
	t.Setenv("INFRA_KAFKA_SASL_MECHANISM", "scram-sha-256")
	t.Setenv("ADDP_INFRA_MESSAGE_PROVIDER", "redpanda")
	redpanda, err := FromEnvironment("transfer", "fixture").ClientInfo("consumer")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADDP_INFRA_MESSAGE_PROVIDER", "kafka")
	kafka, err := FromEnvironment("transfer", "fixture").ClientInfo("consumer")
	if err != nil || !reflect.DeepEqual(redpanda, kafka) || kafka["bootstrap_servers"] != "platform-broker:29092" || kafka["username"] != "transfer" {
		t.Fatal("providers did not bind the same Kafka protocol connection", err)
	}
	t.Setenv("ADDP_INFRA_MESSAGE_PROVIDER", "unsupported")
	if _, err := FromEnvironment("transfer", "fixture").ClientInfo("consumer"); err == nil {
		t.Fatal("unknown platform message provider accepted")
	}
}
