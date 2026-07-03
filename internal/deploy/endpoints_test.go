package deploy

import "testing"

func TestEndpoints_FlattensAndSorts(t *testing.T) {
	c, err := Parse("testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	eps := c.Endpoints()
	// 9 endpoints total (8 core apps + the Configurator endpoint under yves_eu).
	if len(eps) != 9 {
		t.Fatalf("got %d endpoints, want 9: %+v", len(eps), eps)
	}
	// Sorted by Host ascending — first is backend-api.eu.spryker.local.
	if eps[0].Host != "backend-api.eu.spryker.local" {
		t.Errorf("eps[0].Host = %q, want backend-api.eu.spryker.local", eps[0].Host)
	}
	byHost := map[string]Endpoint{}
	for _, e := range eps {
		byHost[e.Host] = e
	}
	// zed app, explicit entry-point BackendApi.
	if e := byHost["backend-api.eu.spryker.local"]; e.Application != "zed" || e.EntryPoint != "BackendApi" {
		t.Errorf("backend-api = %+v, want app=zed entry=BackendApi", e)
	}
	// yves: no explicit entry-point -> derived "Yves"; session namespace 2.
	if e := byHost["yves.eu.spryker.local"]; e.Application != "yves" || e.EntryPoint != "Yves" || e.SessionNamespace != "2" {
		t.Errorf("yves = %+v, want app=yves entry=Yves ns=2", e)
	}
	// yves: Region drives SPRYKER_CODE_BUCKET — must resolve (either the
	// endpoint's own explicit region or the group's fallback), never empty.
	if e := byHost["yves.eu.spryker.local"]; e.Region != "EU" {
		t.Errorf("yves.Region = %q, want EU", e.Region)
	}
	// backoffice: derived entry-point "Backoffice" (confirmed against
	// ~/www/suite/public/Backoffice and deploy.web.yml's own
	// `entry-point: Backoffice`), ns 3.
	if e := byHost["backoffice.eu.spryker.local"]; e.Application != "backoffice" || e.EntryPoint != "Backoffice" || e.SessionNamespace != "3" {
		t.Errorf("backoffice = %+v, want app=backoffice entry=Backoffice ns=3", e)
	}
	// merchant-portal: explicit MerchantPortal, ns 1.
	if e := byHost["mp.eu.spryker.local"]; e.Application != "merchant-portal" || e.EntryPoint != "MerchantPortal" || e.SessionNamespace != "1" {
		t.Errorf("mp = %+v, want app=merchant-portal entry=MerchantPortal ns=1", e)
	}
	// glue-storefront: derived entry-point "GlueStorefront".
	if e := byHost["glue-storefront.eu.spryker.local"]; e.Application != "glue-storefront" || e.EntryPoint != "GlueStorefront" {
		t.Errorf("glue-storefront = %+v, want app=glue-storefront entry=GlueStorefront", e)
	}
}

// TestDefaultStore covers the cross-slice contract point (plans/README.md +
// phase1c-up-routing.md amendment 3): Task 2's SprykerEnv golden test calls
// c.DefaultStore() directly, so the method must exist and be stable before
// Task 2 starts. Not in the Task 1 brief verbatim; added here because this is
// the only file in this slice that owns Config methods.
func TestDefaultStore(t *testing.T) {
	c, err := Parse("testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := c.DefaultStore(); got != "DE" {
		t.Errorf("DefaultStore() = %q, want DE", got)
	}
}
