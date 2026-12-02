const USER_CARDS = ["totalUsers", "recentUsers"];

export const cardPermissionRequirements = (
	cardId,
	{ compliance = [], patching = [], alerting = [] } = {},
) => {
	if (USER_CARDS.includes(cardId)) return ["can_view_users"];
	if (cardId === "recentCollection") return ["can_view_hosts"];
	if (cardId === "packageTrends") return ["can_view_packages"];
	if (cardId === "complianceStats" || compliance.includes(cardId)) {
		return ["can_view_hosts", "can_view_reports"];
	}
	if (patching.includes(cardId)) return ["can_view_hosts"];
	if (cardId === "deliveryByDestination") {
		return [
			"can_view_hosts",
			"can_manage_notifications",
			"can_view_notification_logs",
		];
	}
	if (alerting.includes(cardId)) return ["can_view_hosts", "can_view_reports"];
	return [];
};

export const isCardPermitted = (cardId, permissions, widgetIds) =>
	cardPermissionRequirements(cardId, widgetIds).every(
		(key) => permissions?.[key] === true,
	);
