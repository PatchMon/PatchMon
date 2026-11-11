import { lazy, Suspense } from "react";

const LazyPackageInstall = lazy(() => import("./MacOSPackageInstall"));
const LazyProfileDownload = lazy(() => import("./MacOSProfileDownload"));
const LazySkippedNotice = lazy(() => import("./MacSkippedNotice"));
const LazyOptionToggle = lazy(() => import("./OptionToggle"));

export const MacOSPackageInstall = (props) => (
	<Suspense fallback={null}>
		<LazyPackageInstall {...props} />
	</Suspense>
);

export const MacOSProfileDownload = (props) => (
	<Suspense fallback={null}>
		<LazyProfileDownload {...props} />
	</Suspense>
);

export const MacSkippedNotice = (props) => (
	<Suspense fallback={null}>
		<LazySkippedNotice {...props} />
	</Suspense>
);

export const OptionToggle = (props) => (
	<Suspense fallback={null}>
		<LazyOptionToggle {...props} />
	</Suspense>
);
