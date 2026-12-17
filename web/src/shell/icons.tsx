import {
  Activity,
  AlertTriangle,
  Bell,
  Building2,
  Camera,
  CreditCard,
  FileBarChart,
  LayoutDashboard,
  LifeBuoy,
  MapPin,
  ScrollText,
  Settings,
  Users,
  Wrench,
  type LucideIcon,
} from 'lucide-react';

// The server sends menu[].icon as a free string; map known names and ids, fall back by id.
const BY_NAME: Record<string, LucideIcon> = {
  dashboard: LayoutDashboard,
  'layout-dashboard': LayoutDashboard,
  sites: MapPin,
  'map-pin': MapPin,
  map: MapPin,
  building: Building2,
  devices: Camera,
  camera: Camera,
  cctv: Camera,
  incidents: AlertTriangle,
  'alert-triangle': AlertTriangle,
  alert: AlertTriangle,
  maintenance: Wrench,
  wrench: Wrench,
  notifications: Bell,
  bell: Bell,
  reports: FileBarChart,
  'file-bar-chart': FileBarChart,
  chart: FileBarChart,
  users: Users,
  settings: Settings,
  subscription: CreditCard,
  'credit-card': CreditCard,
  audit: ScrollText,
  'scroll-text': ScrollText,
  support: LifeBuoy,
  'life-buoy': LifeBuoy,
};

export function menuIcon(icon: string, id: string): LucideIcon {
  return BY_NAME[icon] ?? BY_NAME[id] ?? Activity;
}
