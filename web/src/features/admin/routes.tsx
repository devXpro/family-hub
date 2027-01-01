import { AdminOnly, AuditPage } from '@devxpro/mcp-gatekeeper-ui'
import { useParams } from 'react-router'
import { AdminPage } from './AdminPage'
import { AlertsPage } from './AlertsPage'
import { AllowlistPage } from './AllowlistPage'
import { DeployPage } from './DeployPage'
import { ModulePage } from './ModulePage'
import { ResourcesPage } from './ResourcesPage'

// The superadmin's pages, loaded lazily (family members never download them) and kept from everyone else.

export { ModuleBars } from './ModulePage'
export { ResourcesBars } from './ResourcesPage'

export function AdminHome() {
  return (
    <AdminOnly>
      <AdminPage />
    </AdminOnly>
  )
}

export function AdminDeploy() {
  return (
    <AdminOnly>
      <DeployPage />
    </AdminOnly>
  )
}

export function AdminModule() {
  // A new module id remounts the page, so its sheets and confirmations never leak between modules.
  const { id } = useParams()
  return (
    <AdminOnly>
      <ModulePage key={id} />
    </AdminOnly>
  )
}

export function AdminAllowlist() {
  return (
    <AdminOnly>
      <AllowlistPage />
    </AdminOnly>
  )
}

export function AdminAlerts() {
  return (
    <AdminOnly>
      <AlertsPage />
    </AdminOnly>
  )
}

export function AdminAudit() {
  return (
    <AdminOnly>
      <AuditPage scope="admin" />
    </AdminOnly>
  )
}

export function AdminResources() {
  return (
    <AdminOnly>
      <ResourcesPage />
    </AdminOnly>
  )
}
