package otp

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseAegis(t *testing.T) {
	s := EncodeSecret(seed1)
	doc := `{"version":1,"header":{"slots":null,"params":null},"db":{"version":2,"entries":[
	 {"type":"totp","uuid":"u1","name":"alice","issuer":"GitHub","icon":null,"info":{"secret":"` + s + `","algo":"SHA1","digits":6,"period":30}},
	 {"type":"totp","name":"bob","issuer":"Long","info":{"secret":"` + EncodeSecret(seed512) + `","algo":"SHA512","digits":8,"period":60}},
	 {"type":"steam","name":"gamer","issuer":"Steam","info":{"secret":"` + s + `","algo":"SHA1","digits":5,"period":30}},
	 {"type":"hotp","name":"h","issuer":"H","info":{"secret":"` + s + `","algo":"SHA1","digits":6,"counter":3}},
	 {"type":"motp","name":"m","issuer":"M","info":{"secret":"abcd","pin":"1234"}},
	 {"type":"yandex","name":"y","issuer":"Y","info":{"secret":"` + s + `","pin":"1234"}},
	 {"type":"totp","name":"bad","issuer":"B","info":{"secret":"!!","algo":"SHA1","digits":6,"period":30}},
	 {"type":"totp","name":"md5","issuer":"B","info":{"secret":"` + s + `","algo":"MD5","digits":6,"period":30}}
	]}}`
	es, err := ParseAegis([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 8 {
		t.Fatal(len(es))
	}
	if es[0].Err != nil || es[0].Key.Name() != "GitHub (alice)" || es[0].Key.Code(time.Unix(59, 0)) != "287082" {
		t.Fatalf("%+v", es[0])
	}
	if es[1].Err != nil || es[1].Key.Period != 60 || es[1].Key.Digits != 8 || es[1].Key.Algorithm != SHA512 {
		t.Fatalf("%+v", es[1])
	}
	if es[2].Err != nil || !es[2].Key.Steam || es[2].Key.Code(time.Unix(59, 0)) != "PV9M4" {
		t.Fatalf("%+v", es[2])
	}
	for i, word := range map[int]string{3: "HOTP", 4: "mOTP", 5: "Yandex"} {
		if !errors.Is(es[i].Err, ErrUnsupported) || !strings.Contains(es[i].Err.Error(), word) {
			t.Fatalf("%d: %v", i, es[i].Err)
		}
	}
	if es[6].Err == nil || es[7].Err == nil {
		t.Fatal("bad entries accepted")
	}
	for _, e := range es {
		if e.Err != nil && strings.Contains(e.Err.Error(), s) {
			t.Fatal("secret in error")
		}
	}
}

func TestParseAegisRefused(t *testing.T) {
	for name, doc := range map[string]string{
		"encrypted":   `{"version":1,"header":{"slots":[{"type":1}],"params":{"nonce":"x","tag":"y"}},"db":"BASE64CIPHERTEXT"}`,
		"string db":   `{"version":1,"header":{"slots":null,"params":null},"db":"abc"}`,
		"not json":    `otpauth://totp/x`,
		"version 2":   `{"version":2,"header":{},"db":{"version":2,"entries":[]}}`,
		"db version":  `{"version":1,"header":{"slots":null,"params":null},"db":{"version":9,"entries":[]}}`,
		"bad entries": `{"version":1,"header":{"slots":null,"params":null},"db":{"version":2,"entries":{}}}`,
	} {
		if _, err := ParseAegis([]byte(doc)); !errors.Is(err, ErrAegis) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := ParseAegis(make([]byte, MaxAegisBytes+1)); !errors.Is(err, ErrAegis) {
		t.Fatal(err)
	}
	_, err := ParseAegis([]byte(`{"version":1,"header":{"slots":[{}],"params":{}},"db":"x"}`))
	if err == nil || !strings.Contains(err.Error(), "encrypted") {
		t.Fatal(err)
	}
}
