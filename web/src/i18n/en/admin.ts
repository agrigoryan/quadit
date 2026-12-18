// Strings for the admin part of the app: its pages, the agents' page, and the audit log.

import { adminAgentsStrings } from "@/i18n/en/admin-agents";
import { auditStrings } from "@/i18n/en/admin-audit";
import { adminStrings } from "@/i18n/en/admin-pages";

export const admin = { ...adminStrings, ...adminAgentsStrings, ...auditStrings };
