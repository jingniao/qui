import { isOwner, isViewer } from './auth';
import { viewerCanOpen } from './guards';

export interface NavPage {
  label: string;
  path: string;
  ownerOnly?: boolean;
  /** Other addresses that belong to the same tab. */
  aliases?: string[];
}

export interface NavSection {
  label: string;
  /** Every address below this one lights up the section in the sidebar. */
  base: string;
  iconPath: string;
  pages: NavPage[];
}

export interface NavGroup {
  label?: string;
  sections: NavSection[];
}

// The sidebar shows the sections; the pages of a section are the tabs at the top of the page.
const navGroups: NavGroup[] = [
  {
    sections: [
      {
        label: '总览',
        base: '/dashboard',
        iconPath: 'M4 6a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2H6a2 2 0 01-2-2V6zM14 6a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2h-2a2 2 0 01-2-2V6zM4 16a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2H6a2 2 0 01-2-2v-2zM14 16a2 2 0 012-2h2a2 2 0 012 2v2a2 2 0 01-2 2h-2a2 2 0 01-2-2v-2z',
        pages: [{ label: '系统总览', path: '/dashboard' }]
      },
      {
        label: '用户',
        base: '/users',
        iconPath: 'M16 21v-2a4 4 0 00-4-4H6a4 4 0 00-4 4v2M9 11a4 4 0 100-8 4 4 0 000 8zM22 21v-2a4 4 0 00-3-3.87M16 3.13a4 4 0 010 7.75',
        pages: [{ label: '用户管理', path: '/users' }]
      }
    ]
  },
  {
    label: '线路',
    sections: [
      {
        label: '服务器',
        base: '/nodes',
        iconPath: 'M5 12h14M5 12a2 2 0 01-2-2V6a2 2 0 012-2h14a2 2 0 012 2v4a2 2 0 01-2 2M5 12a2 2 0 00-2 2v4a2 2 0 002 2h14a2 2 0 002-2v-4a2 2 0 00-2-2m-2-4h.01M17 16h.01',
        pages: [
          { label: '服务器列表', path: '/nodes' },
          { label: '版本与更新', path: '/nodes/versions', ownerOnly: true }
        ]
      },
      {
        label: '节点',
        base: '/proxy',
        iconPath: 'M8 7h12m0 0l-4-4m4 4l-4 4m0 6H4m0 0l4 4m-4-4l4-4',
        pages: [
          { label: '节点列表', path: '/proxy/nodes', ownerOnly: true },
          { label: '节点分组', path: '/proxy/groups', ownerOnly: true },
          { label: '隧道管理', path: '/proxy/tunnels', aliases: ['/proxy/tunnel-rules'] },
          { label: '中转方案', path: '/proxy/relay', ownerOnly: true }
        ]
      },
      {
        label: '分流',
        base: '/routing',
        iconPath: 'M9 20l-5.447-2.724A1 1 0 013 16.382V5.618a1 1 0 011.447-.894L9 7m0 13l6-3m-6 3V7m6 10l4.553 2.276A1 1 0 0021 18.382V7.618a1 1 0 00-.553-.894L15 4m0 13V4m0 0L9 7',
        pages: [
          { label: '客户端策略', path: '/routing/client' },
          { label: '节点策略', path: '/routing/rules' },
          { label: '规则集', path: '/routing/services' }
        ]
      }
    ]
  },
  {
    label: '管理',
    sections: [
      {
        label: '审计',
        base: '/access',
        iconPath: 'M9 17v-2m3 2v-4m3 4v-6m2 10H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z',
        pages: [{ label: '访问记录', path: '/access' }]
      },
      {
        label: '系统',
        base: '/system',
        iconPath: 'M12 6V4m0 2a2 2 0 100 4m0-4a2 2 0 110 4m-6 8a2 2 0 100-4m0 4a2 2 0 110-4m0 4v2m0-6V4m6 6v10m6-2a2 2 0 100-4m0 4a2 2 0 110-4m0 4v2m0-6V4',
        pages: [
          { label: '备份恢复', path: '/system/backups' },
          { label: '任务记录', path: '/system/tasks' },
          { label: '操作日志', path: '/system/operations' },
          { label: '系统设置', path: '/system/settings' }
        ]
      }
    ]
  }
];

const canOpen = (page: NavPage) => (!page.ownerOnly || isOwner.value) && (!isViewer.value || viewerCanOpen(page.path));

/** The menu for the signed-in role: no page it cannot open, no empty section or group. */
export function visibleNavGroups(): NavGroup[] {
  return navGroups
    .map(group => ({
      ...group,
      sections: group.sections
        .map(section => ({ ...section, pages: section.pages.filter(canOpen) }))
        .filter(section => section.pages.length)
    }))
    .filter(group => group.sections.length);
}

export function inSection(section: NavSection, path: string) {
  return path === section.base || path.startsWith(`${section.base}/`);
}

export function isPage(page: NavPage, path: string) {
  return page.path === path || !!page.aliases?.includes(path);
}

/** The tabs of a menu page. Undefined on pages below it, such as a detail or an editor. */
export function pageTabs(path: string): NavPage[] | undefined {
  return visibleNavGroups()
    .flatMap(group => group.sections)
    .find(section => section.pages.some(page => isPage(page, path)))?.pages;
}
