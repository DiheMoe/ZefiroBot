// CSP 不允许内联脚本，所以单独放一个文件。
// 要在页面画出来以前运行，否则选的和系统不同时，刷新会先闪一下系统的颜色。
if (!location.pathname.startsWith('/documents/')) {
  const theme = localStorage.getItem('theme')
  if (theme === 'light' || theme === 'dark')
    document.documentElement.dataset.theme = theme
}
