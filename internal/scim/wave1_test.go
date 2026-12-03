package scim

import (
	"net/http/httptest"
	"testing"
)

func TestPaginationStartIndexOverflow(t *testing.T) {
	req := httptest.NewRequest("GET", "/scim/v2/Users?startIndex=2147483648", nil)
	if _, err := pagination(req); err == nil {
		t.Fatal("expected error for startIndex > MaxInt32")
	}
	req2 := httptest.NewRequest("GET", "/scim/v2/Users?startIndex=2147483647&count=10", nil)
	lp, err := pagination(req2)
	if err != nil || lp.start != 2147483647 {
		t.Fatalf("valid max startIndex failed: lp=%+v err=%v", lp, err)
	}
}

func TestExternalIDRejectsNUL(t *testing.T) {
	bad := "abc\x00def"
	if err := validExternal(&bad); err == nil {
		t.Fatal("group validExternal accepted NUL byte")
	}
	ua := userAttrs{UserName: "alice@example.com", ExternalID: &bad}
	if err := ua.validate(); err == nil {
		t.Fatal("userAttrs.validate accepted NUL byte in externalId")
	}
}
