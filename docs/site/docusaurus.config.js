const preview = process.env.DAYGUILD_DOCS_STAGE === '1';
const url = preview ? 'https://dayguild.dev.teraniq.com' : 'https://dayguild.com';
const repo = 'https://github.com/cogniloom/dayguild';

/** @type {import('@docusaurus/types').Config} */
module.exports = {
  title: 'Dayguild Docs',
  tagline: 'Install, configure and operate Dayguild and Dayguild Connect.',
  favicon: 'sun.svg',
  url,
  baseUrl: '/docs/',
  trailingSlash: true,
  baseUrlIssueBanner: false,
  onBrokenAnchors: 'throw',
  staticDirectories: ['generated/static'],
  onBrokenLinks: 'throw',
  markdown: {hooks: {onBrokenMarkdownLinks: 'throw', onBrokenMarkdownImages: 'throw'}},
  presets: [
    ['classic', {
      blog: false, pages: false,
      docs: {
        path: 'generated/docs',
        routeBasePath: '/',
        sidebarPath: require.resolve('./generated/sidebar.json'),
        showLastUpdateTime: false,
      },
      theme: {customCss: require.resolve('./src/css/site.css')},
      sitemap: false,
    }],
  ],
  themes: [
    [require.resolve('@easyops-cn/docusaurus-search-local'), {
      hashed: 'filename', docsRouteBasePath: '/', docsDir: 'generated/docs',
      indexBlog: false, indexPages: false, searchResultLimits: 8,
      explicitSearchResultPath: true, searchBarShortcut: true,
    }],
  ],
  themeConfig: {
    colorMode: {respectPrefersColorScheme: true},
    navbar: {
      title: 'Dayguild Docs',
      logo: {alt: '', src: 'sun.svg'},
      items: [
        {type: 'search', position: 'right'},
        {label: 'Downloads', href: url + '/downloads/', position: 'right', target: '_self'},
        {label: 'GitHub', href: repo, position: 'right'},
      ],
    },
    footer: {
      links: [
        {label: 'Dayguild', href: url + '/', target: '_self'},
        {label: 'Privacy', href: url + '/privacy/', target: '_self'},
        {label: 'Terms', href: url + '/terms/', target: '_self'},
        {label: 'Imprint', href: url + '/imprint/', target: '_self'},
        {label: 'Report a documentation issue', href: repo + '/issues'},
      ],
      copyright: 'Hosted in the EU by an EU provider. Made with love in Switzerland and Estonia.',
    },
    prism: {
      theme: require('prism-react-renderer').themes.github,
      darkTheme: require('prism-react-renderer').themes.dracula,
      additionalLanguages: ['bash', 'powershell', 'http'],
    },
    tableOfContents: {minHeadingLevel: 2, maxHeadingLevel: 3},
  },
};
