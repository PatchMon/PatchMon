const CLIENT_CARDS = new Set([
	"totalHosts",
	"hostsNeedingUpdates",
	"upToDateHosts",
	"hostsNeedingReboot",
	"totalOutdatedPackages",
	"securityUpdates",
	"quickStats",
	"erroredHosts",
	"offlineHosts",
	"osDistribution",
	"osDistributionBar",
	"osDistributionDoughnut",
	"updateStatus",
	"packagePriority",
	"recentCollection",
	"patchingRunStatus",
	"patchingRunOutcomesDoughnut",
	"patchingRunsByType",
	"patchingRecentRuns",
]);

export const isClientCard = (cardId) => CLIENT_CARDS.has(cardId);
