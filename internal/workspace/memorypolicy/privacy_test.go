package memorypolicy

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSensitivityUsesStrictestSignal(t *testing.T) {
	for _, tc := range []struct{ connector, text, want string }{
		{"web", "public article", "public"},
		{"", "unclear note", "work"},
		{"telegram", "project meeting", "work"},
		{"gmail", "a chat", "private"},
		{"sms", "family dinner", "private"},
		{"web", "public article with home address", "private"},
		{"", "salary statement", "private"},
		{"bookmark", "password: hunter2-secret", "vault"},
		{"", "[vault]", "vault"},
		{"", "medical diagnosis", "vault"},
		{"", "seed phrase", "vault"},
		{"", "身份证号 " + "110101" + "19900101" + "1234", "vault"},
		{"", "credit card 4111 1111 1111 1111", "vault"},
		{"", "-----BEGIN " + "PRIVATE KEY-----", "vault"},
		{"", "API_KEY=sk-test-1234567890", "vault"},
	} {
		score, drawer, reason := ScoreSensitivity(SensitivityInput{Connector: tc.connector, Text: tc.text})
		if score < 0 || score > 1 || drawer != tc.want || reason == "" || DefaultDrawerThresholds().DrawerForScore(score) != drawer {
			t.Errorf("%+v got %v %s %s", tc, score, drawer, reason)
		}
	}
}
func TestLegacyPolicyAndCloudCeiling(t *testing.T) {
	var p Policy
	if err := json.Unmarshal([]byte(`{"sensitivity":{"allowTrustedCloudSensitive":true}}`), &p); err != nil {
		t.Fatal(err)
	}
	if Normalize(p).Sensitivity.DrawerThresholds != DefaultDrawerThresholds() {
		t.Fatal("legacy thresholds")
	}
	for _, tier := range []string{"trusted_cloud", "restricted", "unknown", "local"} {
		for _, trusted := range []bool{false, true} {
			if slices.Contains(AllowedDrawersForTrustTier(tier, trusted), "vault") != (tier == "local") {
				t.Fatal(tier, trusted)
			}
		}
	}
}

func TestOrdinaryMailIdentifiersAndDiagnosticsStayOutsideVault(t *testing.T) {
	for _, text := range []string{
		"Order 1234567890123456", "Order 0000000000000000", "Tracking 4111111111111112", "BPAY ref 7992739871300000",
		"1797571837428", "https://x.com/i/status/1873429184729183749",
		"https://example.org/order/4111111111111111", "HTTPS://example.org/?id=5555555555554444",
		"41111111-1111-1111-aaaa-000000000000", "A4111111111111111", "4111111111111111X",
		"4111-1111-1111-1111-0000", "0000 4111 1111 1111 1111", "缓存诊断", "network diagnosis",
	} {
		if _, drawer, _ := ScoreSensitivity(SensitivityInput{Connector: "gmail", Text: text}); drawer == DrawerVault {
			t.Errorf("unexpected vault classification for %q", text)
		}
	}
}

func TestPaymentCardsAndMedicalDiagnosesRequireVault(t *testing.T) {
	for _, text := range []string{
		"4222222222222", "4111111111111111", "4111 1111 1111 1111", "5555-5555-5555-4444",
		"2221 0000 0000 0009", "378282246310005", "3782-822463-10005",
		"6011111111111117", "3530111333300000", "clinical diagnosis", "diagnosed with",
		"确诊", "医学诊断", "病理诊断", "诊断报告", "诊断书",
	} {
		if _, drawer, _ := ScoreSensitivity(SensitivityInput{Connector: "gmail", Text: text}); drawer != DrawerVault {
			t.Errorf("missing vault classification for %q", text)
		}
	}
}

func TestPersonalMailProseStaysPrivate(t *testing.T) {
	for _, text := range []string{
		"Forgot your password? Click here", "Forgot your password? Click here to reset your password",
		"Use your email and password to sign in", "Your password has been updated",
		"Your password is required", "Your password is incorrect.", "Your passphrase is case-sensitive.",
		"Your credit card statement is available. Amount due: $420.00", "Manage your debit card",
		"Please bring your passport", "Please bring your passport to the airport", "Update your bank account settings",
		"修改密码", "密码是不能为空", "银行卡", "银行账号", "身份证", "护照", "税号", "私密",
	} {
		score, drawer, _ := ScoreSensitivity(SensitivityInput{Connector: "gmail", Text: text})
		if score != .72 || drawer != DrawerPrivate {
			t.Errorf("%q got %v %s, want private", text, score, drawer)
		}
	}
}

func TestProsePlaceholdersAndUnrelatedNumbersStayOutsideVault(t *testing.T) {
	for _, text := range []string{
		"讨论 PCAS 保险库 和 vault 功能", "讨论 PCAS 保险库 和 Obsidian vault", "#vaulting",
		"讨论 API key 配置方式", "Rotate your private key", "Request an access token", "client secret",
		"bearer of good news", "Bearer short", "密钥管理", "口令", "password: abc",
		"password: REQUIRED", "password: reset", "password: forgot", "password: none", "password: empty",
		"password: hidden", "password: REDACTED.", "password: Click here", "password: here", "password: link",
		"password: n/a", "password=****", "密码：••••", "password: XXxx", "password: ....", "password: ----",
		"Password is expired", "Password is invalid", "Password is already set", "Password is encrypted",
		"passport: E123", "TFN 12 3", "iban DE89", "passport:\n1234567", "passport:             E1234567",
		"passport renewal 2026", "bank account settings for 2026", "https://example.org/?passport:12345",
		"passport: https://example.org/12345", "https://example.org/123-45-6789",
		"110101" + "19901301" + "1234", "110101" + "19900132" + "1234",
	} {
		if _, drawer, _ := ScoreSensitivity(SensitivityInput{Connector: "gmail", Text: text}); drawer == DrawerVault {
			t.Errorf("unexpected vault classification for %q", text)
		}
	}
}

func TestExplicitMarkersCredentialsAndSensitiveIDsRequireVault(t *testing.T) {
	for _, text := range []string{
		"[vault] secret", "#Vault", "strictly confidential", "intimate secret", "seed-phrase",
		"recovery_phrase", "mnemonic phrase", "绝密", "隐私秘密", "助记词",
		"-----BEGIN RSA " + "PRIVATE KEY-----", "sk-test-1234567890", "ghp_abcdefghijkl", "AKIA" + "0123456789ABCDEF",
		"pcas_mcp_abcdefghijkl", "AIza01234567890123456789", "xoxb-0123456789", "Bearer abcdef.123456789",
		"password: hunter2", "password=MyS3cr3t!", "password is hunter2", "passphrase: abcd",
		"passwd: 1234", "API_KEY=abc12345678", "我的密码是 abc12345", "密码：12345678", "密钥为abcd", "口令=1234",
		"private_key: 0xdeadbeef1234", "client-secret=abcd", "access token: xyz123", "secretKey=abcd",
		"password: hidden, password: hunter2", "password: strong",
		"123-45-6789", "110101" + "19900101" + "1234", "110101" + "19900101" + "123X", "passport: E1234567", "passport number: E1234567",
		"TFN 123 456 789", "IBAN DE89370400440532013000", "bank account: 012-345678", "account number #1234",
		"account no. 1234", "routing number: 1234", "credit card 1234", "debit card: 1234", "card number 1234",
		"SSN 1234", "social security 1234", "national ID 1234", "tax file 1234", "ID number 1234", "ID no. 1234",
		"身份证号 12345678", "护照号 " + "E1234" + "5678", "银行卡号 " + "622202" + "1234567890", "银行账号为1234", "税号：1234",
	} {
		score, drawer, _ := ScoreSensitivity(SensitivityInput{Connector: "web", Text: text})
		if score != .96 || drawer != DrawerVault {
			t.Errorf("%q got %v %s, want vault", text, score, drawer)
		}
	}
}

func TestEmailConfidentialityDisclaimerStaysOutsideVault(t *testing.T) {
	for _, text := range []string{
		"Your service update is complete.\n\nThis email and any attachments are strictly confidential and intended solely for the addressee.",
		"Carrier notice.\nThe information contained in this e-mail is strictly confidential.",
		"Notice: This communication is strictly confidential.\nThank you.",
		"STRICTLY CONFIDENTIAL — intended only for the named recipient; unauthorized disclosure is prohibited.",
	} {
		score, drawer, _ := ScoreSensitivity(SensitivityInput{Connector: "gmail", Text: text})
		if drawer == DrawerVault || score >= .85 {
			t.Errorf("email disclaimer %q unexpectedly locked in vault (%v %s)", text, score, drawer)
		}
	}

	// Real secrets alongside a disclaimer, or standalone strictly confidential
	// outside a boilerplate disclaimer, must still lock into vault.
	for _, tc := range []struct{ connector, text string }{
		{"gmail", "API_KEY=sk-test-1234567890.\nThis email is strictly confidential."},
		{"gmail", "This email contains password: hunter2 and is strictly confidential."},
		{"gmail", "Heading: strictly confidential project dossier."},
		{"web", "This email is strictly confidential."},
	} {
		score, drawer, _ := ScoreSensitivity(SensitivityInput{Connector: tc.connector, Text: tc.text})
		if score != .96 || drawer != DrawerVault {
			t.Errorf("%+v got %v %s, want vault", tc, score, drawer)
		}
	}
}
