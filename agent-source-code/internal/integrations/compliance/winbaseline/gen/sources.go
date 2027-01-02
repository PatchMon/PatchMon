package main

import (
	"fmt"

	"patchmon-agent/internal/integrations/compliance/winbaseline"
)

var roleFiles = map[string]string{
	winbaseline.RoleDomainController: "domain-controller",
	winbaseline.RoleMember:           "domain-member",
	winbaseline.RoleWorkgroup:        "workgroup-member",
}

func manifestURL(year int, role string) string {
	return fmt.Sprintf(manifests, osconfig, fmt.Sprintf("azure-security-baseline-windows-server-%d-%s.yaml", year, role))
}

var sources = map[string]source{
	"2025.md":                     {fmt.Sprintf(docsPath, docs2025, "guest-configuration-baseline-windows-server-2025.md"), "798afb9f8ac84ed2dfb2d9862689a3a822a4d0f4af99cc91e51925e514fb3861"},
	"older.md":                    {fmt.Sprintf(docsPath, docsOlder, "guest-configuration-baseline-windows.md"), "f0d8dcd15de5146e04cdc9e81a8ed7d1dfa1f6a3e45dc2154d9435ed33677ee4"},
	"2016-domain-controller.yaml": {manifestURL(2016, "domain-controller"), "11fa8ca8a3faeb02944471ac71984f219964df190fdacd4fdd7435a6e328af59"},
	"2016-domain-member.yaml":     {manifestURL(2016, "domain-member"), "b0ea0cdb627d8224998fbba27949abd12c6db0585d45fd6ccc4a72d5d5a1584e"},
	"2016-workgroup-member.yaml":  {manifestURL(2016, "workgroup-member"), "6ebe4d74e58899a55e08766643b3421312d412ed506022ad777c4db9409fc84c"},
	"2019-domain-controller.yaml": {manifestURL(2019, "domain-controller"), "7d015ecffb4c82e63bc6d39702e33b72806554ba9e8d13defaf1b6d58f8dd289"},
	"2019-domain-member.yaml":     {manifestURL(2019, "domain-member"), "50ce37aca9164e1b3887d71d0f1ecf53e31412f82c8c9489e447383cd76eeb04"},
	"2019-workgroup-member.yaml":  {manifestURL(2019, "workgroup-member"), "c673479154ca16ba890afb06deea3d4c757ae417dc4f86421e6255bcbb04db4c"},
	"2022-domain-controller.yaml": {manifestURL(2022, "domain-controller"), "07ff1c5c9f0e07fca9e8417131105cce67803d16575e791acb17ffe75580ead6"},
	"2022-domain-member.yaml":     {manifestURL(2022, "domain-member"), "84ab5cd4da1da20fd1195295dc3cfdd9f9783023e100ce006437d556733a176e"},
	"2022-workgroup-member.yaml":  {manifestURL(2022, "workgroup-member"), "cc71de2d9d8f84cd86e2133d5563bf6c88e41d514762b886e9cefaafd0f292e2"},
}
