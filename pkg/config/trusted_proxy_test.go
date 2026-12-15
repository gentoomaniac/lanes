package config_test

import (
	"reflect"
	"testing"

	"github.com/alecthomas/kong"

	"github.com/gentoomaniac/lanes/pkg/config"
)

func TestTrustedProxiesParsing(t *testing.T) {
	tests := []struct {
		text    string
		want    []string
		wantErr bool
	}{
		{"10.0.0.1", []string{"10.0.0.1/32"}, false},
		{"172.16.0.5/12", []string{"172.16.0.0/12"}, false},
		{"fd00::1", []string{"fd00::1/128"}, false},
		{"::ffff:10.0.0.1", []string{"10.0.0.1/32"}, false},
		{"::ffff:10.0.0.0/104", []string{"10.0.0.0/8"}, false},
		{"10.0.0.0/8, 172.18.0.0/16,", []string{"10.0.0.0/8", "172.18.0.0/16"}, false},
		{",10.0.0.1,,", []string{"10.0.0.1/32"}, false},
		{"", nil, false},
		{" , ", nil, false},
		{"::ffff:0:0/64", nil, true},
		{"traefik", nil, true},
		{"10.0.0.1,traefik", nil, true},
	}
	for _, test := range tests {
		var proxies config.TrustedProxies
		err := proxies.UnmarshalText([]byte(test.text))
		var got []string
		for _, prefix := range proxies {
			got = append(got, prefix.String())
		}
		if (err != nil) != test.wantErr || !reflect.DeepEqual(got, test.want) {
			t.Errorf("%q: got %v, %v; want %v (error %v)", test.text, got, err, test.want, test.wantErr)
		}
	}
}

func TestTrustedProxiesComeFromTheEnvironment(t *testing.T) {
	tests := []struct {
		env  string
		want []string
	}{
		{"", nil},
		{"10.0.0.1", []string{"10.0.0.1/32"}},
		{"10.0.0.0/8, fd00::/8,", []string{"10.0.0.0/8", "fd00::/8"}},
	}
	for _, test := range tests {
		t.Setenv("TRUSTED_PROXIES", test.env)
		var cfg config.Config
		parser, err := kong.New(&cfg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parser.Parse(nil); err != nil {
			t.Fatalf("%q: %v", test.env, err)
		}
		var got []string
		for _, prefix := range cfg.TrustedProxies {
			got = append(got, prefix.String())
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%q: got %v, want %v", test.env, got, test.want)
		}
	}
}
