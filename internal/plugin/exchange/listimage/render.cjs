const { chromium } = require('playwright')

async function main([page, output]) {
  const browser = await chromium.launch()
  try {
    const tab = await browser.newPage({ viewport: { width: 720, height: 800 }, deviceScaleFactor: 2 })
    await tab.goto(`file://${page}`)
    await tab.locator('.list').screenshot({ path: output })
  }
  finally {
    await browser.close()
  }
}

main(process.argv.slice(2)).catch((err) => {
  console.error(err)
  process.exit(1)
})
