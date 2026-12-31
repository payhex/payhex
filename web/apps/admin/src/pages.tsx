import { lazy } from "react";

export const OverviewPage = lazy(() => import("./pages/OverviewPage").then(({ OverviewPage }) => ({ default: OverviewPage })));
export const TransfersPage = lazy(() => import("./pages/TransfersPage").then(({ TransfersPage }) => ({ default: TransfersPage })));
export const OrdersPage = lazy(() => import("./pages/OrdersPage").then(({ OrdersPage }) => ({ default: OrdersPage })));
export const AccountsPage = lazy(() => import("./pages/AccountsPage").then(({ AccountsPage }) => ({ default: AccountsPage })));
export const LinksPage = lazy(() => import("./pages/LinksPage").then(({ LinksPage }) => ({ default: LinksPage })));
export const CompliancePage = lazy(() => import("./pages/CompliancePage").then(({ CompliancePage }) => ({ default: CompliancePage })));
export const TreasuryPage = lazy(() => import("./pages/TreasuryPage").then(({ TreasuryPage }) => ({ default: TreasuryPage })));
export const AppsPage = lazy(() => import("./pages/AppsPage").then(({ AppsPage }) => ({ default: AppsPage })));
export const WebhooksPage = lazy(() => import("./pages/WebhooksPage").then(({ WebhooksPage }) => ({ default: WebhooksPage })));
export const SystemPage = lazy(() => import("./pages/SystemPage").then(({ SystemPage }) => ({ default: SystemPage })));
