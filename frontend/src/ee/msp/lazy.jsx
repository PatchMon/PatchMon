import { lazy, Suspense } from "react";

const LazyEditClientUserModal = lazy(
	() => import("./manage/EditClientUserModal"),
);

export const EditClientUserModal = (props) => (
	<Suspense fallback={null}>
		<LazyEditClientUserModal {...props} />
	</Suspense>
);
