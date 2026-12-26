import { lazy, Suspense } from "react";

const LazyEditClientUserModal = lazy(
	() => import("./manage/EditClientUserModal"),
);

const LazyWaitingAccounts = lazy(() => import("./manage/WaitingAccounts"));

export const EditClientUserModal = (props) => (
	<Suspense fallback={null}>
		<LazyEditClientUserModal {...props} />
	</Suspense>
);

export const WaitingAccounts = () => (
	<Suspense fallback={null}>
		<LazyWaitingAccounts />
	</Suspense>
);
