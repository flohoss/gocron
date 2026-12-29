const { defineConfig } = require('cypress');

const screenshots = process.env.SCREENSHOTS === '1';

module.exports = defineConfig({
  e2e: {
    supportFile: false,
    baseUrl: process.env.CYPRESS_baseUrl || 'http://localhost:5173',
    ...(screenshots
      ? {
          specPattern: 'cypress/screenshot/*.cy.js',
          screenshotsFolder: 'screenshots',
          trashAssetsBeforeRuns: true,
          viewportWidth: 1300,
          viewportHeight: 800,
          testTimeout: 120000,
        }
      : {}),
    setupNodeEvents(on, config) {
      if (!screenshots) return config;

      on('before:browser:launch', (browser, launchOptions) => {
        if (browser.name === 'chrome') {
          launchOptions.args = launchOptions.args.filter((arg) => !arg.startsWith('--window-size') && !arg.startsWith('--force-device-scale-factor'));
          // Leaves a 1300x800 viewport; the 2x scale produces 2600x1600 assets.
          launchOptions.args.push('--window-size=1300,887');
          launchOptions.args.push('--force-device-scale-factor=2');
        }
        return launchOptions;
      });

      return config;
    },
  },
});
