const exampleJobCount = 5;
const runningJobName = 'Example Scheduled Happy Path';
const runningJobSlug = 'example-scheduled-happy-path';

function setColorScheme(value) {
  return cy.then(() =>
    Cypress.automation('remote:debugger:protocol', {
      command: 'Emulation.setEmulatedMedia',
      params: { features: [{ name: 'prefers-color-scheme', value }] },
    })
  );
}

// Avoid showing a focus ring around an auto-focused control in the screenshots.
function blurActiveElement() {
  return cy.document().then((doc) => {
    doc.activeElement?.blur();
  });
}

describe('README screenshots', () => {
  before(() => {
    // The backend starts with an empty database, so one batch creates the
    // single history run shown for every example job.
    cy.request({ method: 'POST', url: '/api/jobs', timeout: 120000 });
  });

  it('captures a running job on the overview', () => {
    cy.request('POST', `/api/jobs/${runningJobSlug}`);

    setColorScheme('light');
    cy.visit('/');
    cy.get('[data-test-id="job-link"]').should('have.length', exampleJobCount);
    cy.contains('[data-test-id="job-link"]', runningJobName).find('.loading').should('exist');
    cy.wait(1000);
    cy.screenshot('jobs-light', { capture: 'viewport' });

    setColorScheme('dark');
    cy.wait(100);
    cy.screenshot('jobs-dark', { capture: 'viewport' });
  });

  for (const theme of ['light', 'dark']) {
    it(`captures the ${theme} theme`, () => {
      setColorScheme(theme);

      cy.visit('/');
      cy.contains('[data-test-id="job-link"]', runningJobName).click();
      cy.get('[data-run-id]').should('have.length', 2);
      cy.get('code', { timeout: 30000 }).should(($codes) => {
        const finished = [...$codes].filter((code) => code.textContent.includes('Job finished'));
        expect(finished.length).to.be.at.least(2);
      });
      cy.wait(300);
      cy.screenshot(`job-${theme}`, { capture: 'viewport' });

      cy.visit('/commands');
      cy.get('[data-test-id="env-select"]').should('be.visible').select('Example Env Expansion');
      cy.get('input[placeholder="Command"]').type('echo "value=${TEST_VALUE}"', { parseSpecialCharSequences: false }).type('{enter}');
      cy.get('code').should(($codes) => {
        const outputs = [...$codes].map((code) => code.textContent.trim());
        expect(outputs).to.include('value=default-value');
      });
      cy.get('input[placeholder="Command"]').type('whoami{enter}');
      cy.contains('code', 'command "whoami" is not allowed', { timeout: 15000 }).should('exist');
      blurActiveElement();
      cy.wait(300);
      cy.screenshot(`terminal-${theme}`, { capture: 'viewport' });

      cy.visit('/');
      cy.get('[data-test-id="select-button"]').click();
      cy.get('#selectModal').should('have.attr', 'open');
      cy.contains('h3', 'Select Jobs').should('be.visible');
      blurActiveElement();
      cy.wait(300);
      cy.screenshot(`filter-${theme}`, { capture: 'viewport' });

      cy.visit('/api/docs', {
        onBeforeLoad(win) {
          win.localStorage.setItem('mosaic-theme', JSON.stringify({ mode: theme, version: 0 }));
          win.document.documentElement.setAttribute('data-theme', theme);
        },
      });
      cy.contains('GoCron API', { timeout: 30000 }).should('exist');
      cy.wait(800);
      cy.screenshot(`api-${theme}`, { capture: 'viewport' });
    });
  }
});
