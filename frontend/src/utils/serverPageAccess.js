export const licencePagePermissions = (adminMode) =>
	adminMode === true
		? ["can_manage_license", "can_manage_billing"]
		: ["can_manage_license"];
export const BILLING_PAGE_PERMISSIONS = ["can_manage_billing"];
export const SUPPORT_PAGE_PERMISSIONS = ["can_use_support"];

export const canOpenLicencePage = ({ adminMode, hasPermission }) =>
	licencePagePermissions(adminMode).some((p) => hasPermission(p));

export const canOpenBillingPage = ({ hasPermission }) =>
	BILLING_PAGE_PERMISSIONS.some((p) => hasPermission(p));

export const canOpenSupportPage = ({ hasPermission }) =>
	SUPPORT_PAGE_PERMISSIONS.some((p) => hasPermission(p));
