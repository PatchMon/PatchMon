import { createContext, useContext } from "react";

export const PageHeaderContext = createContext(null);

export const usePageHeaderSlots = () => useContext(PageHeaderContext);
