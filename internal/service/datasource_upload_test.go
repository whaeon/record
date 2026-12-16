package service

import "testing"

func TestUploadClientHasNoOverallTimeout(t *testing.T) {
	svc := NewDatasourceService("http://datasource:8090", nil)
	if svc.client.Timeout == 0 || svc.backfillClient.Timeout == 0 {
		t.Fatal("ordinary/backfill clients should keep their bounded timeouts")
	}
	if svc.uploadClient == nil || svc.uploadClient.Timeout != 0 {
		t.Fatalf("upload client timeout = %v, want no overall timeout", svc.uploadClient.Timeout)
	}
}
