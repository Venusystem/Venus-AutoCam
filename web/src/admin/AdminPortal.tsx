import { navigate, useRoute } from '@/lib/router';
import { PageHeader } from '@/components/common';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Overview } from './Overview';
import { Companies } from './Companies';
import { Packages } from './Packages';
import { Agents, PlatformAudit, Usage } from './Operations';
import { Tickets } from './Tickets';
import { MetadataEditor } from './Metadata';

const TABS = [
  { id: 'overview', label: 'Overview', C: Overview },
  { id: 'companies', label: 'Companies', C: Companies },
  { id: 'packages', label: 'Packages', C: Packages },
  { id: 'agents', label: 'Agents', C: Agents },
  { id: 'usage', label: 'Usage', C: Usage },
  { id: 'tickets', label: 'Support tickets', C: Tickets },
  { id: 'metadata', label: 'Metadata', C: MetadataEditor },
  { id: 'audit', label: 'Platform audit', C: PlatformAudit },
] as const;

export default function AdminPortal() {
  const route = useRoute();
  const tab = TABS.some((t) => t.id === route.view) ? route.view : 'overview';
  return (
    <div>
      <PageHeader
        title="Platform administration"
        description="ATOVA staff only. Every action in this portal is recorded in the platform audit log. Company monitoring data is only visible through a customer-issued support grant."
      />
      <Tabs value={tab} onValueChange={(v) => navigate({ portal: 'admin', view: v })}>
        <TabsList aria-label="Admin sections" className="max-w-full">
          {TABS.map((t) => (
            <TabsTrigger key={t.id} value={t.id}>
              {t.label}
            </TabsTrigger>
          ))}
        </TabsList>
        {TABS.map((t) => (
          <TabsContent key={t.id} value={t.id}>
            {tab === t.id && <t.C />}
          </TabsContent>
        ))}
      </Tabs>
    </div>
  );
}
