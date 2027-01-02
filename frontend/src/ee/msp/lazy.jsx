import { lazy, Suspense } from "react";

const LazyAddUserModal = lazy(() => import("./manage/AddUserModal"));

const LazyEditClientUserModal = lazy(
	() => import("./manage/EditClientUserModal"),
);

const LazyMakeStaffModal = lazy(() => import("./manage/MakeStaffModal"));

const LazyWaitingAccounts = lazy(() => import("./manage/WaitingAccounts"));

export const AddUserModal = (props) => (
	<Suspense fallback={null}>
		<LazyAddUserModal {...props} />
	</Suspense>
);

export const MakeStaffModal = (props) => (
	<Suspense fallback={null}>
		<LazyMakeStaffModal {...props} />
	</Suspense>
);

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
