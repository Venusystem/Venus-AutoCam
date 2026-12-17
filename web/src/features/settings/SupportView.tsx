import { can } from '@/lib/permissions';
import { useSession } from '@/lib/session';
import { EmptyState, PageHeader } from '@/components/common';
import { SupportGrants } from './SupportGrants';

export default function SupportView() {
  const me = useSession();
  return (
    <div>
      <PageHeader title="Support" description="Get help from ATOVA Technologies and control their access to your data." />
      {can(me, 'company.manage') ? (
        <SupportGrants />
      ) : (
        <EmptyState title="Contact your company administrator">
          Only company administrators can grant ATOVA support temporary access to your company's data.
        </EmptyState>
      )}
    </div>
  );
}
