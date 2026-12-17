import { useQuery } from '@tanstack/react-query';
import { api } from '@/lib/api';
import { EmptyState, PageHeader, Panel, QueryView } from '@/components/common';
import { AuditTable } from './AuditTable';

export default function AuditView() {
  const q = useQuery({ queryKey: ['audit'], queryFn: api.audit });
  return (
    <div>
      <PageHeader title="Audit log" description="Security-relevant actions in this company (latest 500), including ATOVA support access." />
      <Panel title="Entries">
        <QueryView query={q} empty={<EmptyState title="No audit entries" />}>
          {(rows) => <AuditTable rows={rows} />}
        </QueryView>
      </Panel>
    </div>
  );
}
