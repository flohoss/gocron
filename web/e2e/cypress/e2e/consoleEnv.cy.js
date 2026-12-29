describe('Terminal job environments', () => {
  it('should execute a command with the selected job environment', () => {
    cy.visit('/commands');

    // SLEEP_TIME is 99 for this job vs the 5 default, so 99 proves the job
    // env was applied to the console command.
    cy.get('[data-test-id="env-select"]').select('E2E Job Env Overrides Default');
    cy.get('input[placeholder="Command"]').type('printenv SLEEP_TIME{enter}');

    cy.contains('code', 'Setting environment variables: SLEEP_TIME', { timeout: 15000 }).should('exist');
    cy.contains('code', '99', { timeout: 15000 }).should('exist');
  });

  it('should expand command arguments with the selected job environment', () => {
    cy.visit('/commands');

    // The allow-list path runs without a shell, so argument-position
    // variables only resolve when the backend expands them before launch;
    // sleep=99 proves ${SLEEP_TIME} was expanded against the job env
    // (99) rather than treated as a literal string.
    cy.get('[data-test-id="env-select"]').select('E2E Job Env Overrides Default');
    cy.get('input[placeholder="Command"]').type('echo sleep=${SLEEP_TIME}', { parseSpecialCharSequences: false }).type('{enter}');

    cy.contains('code', 'sleep=99', { timeout: 15000 }).should('exist');
  });

  it('should execute without envs when no job is selected', () => {
    cy.visit('/commands');

    cy.get('[data-test-id="env-select"]').should('have.value', '');
    cy.get('input[placeholder="Command"]').type('echo plain{enter}');

    cy.contains('code', 'Setting environment variables', { timeout: 15000 }).should('not.exist');
    cy.contains('code', 'Executing command: echo plain', { timeout: 15000 }).should('exist');
    cy.contains('code', 'plain', { timeout: 15000 }).should('exist');
  });

  it('should preselect the job environment from the job detail terminal button', () => {
    cy.visit('/');

    cy.contains('[data-test-id="job-link"]', 'E2E Job Env Overrides Default').click();
    cy.get('[data-test-id="job-terminal-button"]').click();

    cy.location('pathname').should('eq', '/commands');
    cy.location('search').should('eq', '?job=e2e-job-env-overrides-default');
    cy.get('[data-test-id="env-select"]').should('have.value', 'e2e-job-env-overrides-default');
    cy.get('input[placeholder="Command"]').type('printenv SLEEP_TIME{enter}');

    cy.contains('code', 'Setting environment variables: SLEEP_TIME', { timeout: 15000 }).should('exist');
    cy.contains('code', '99', { timeout: 15000 }).should('exist');
  });

  it('should preselect the job environment from the terminal URL', () => {
    cy.visit('/commands?job=e2e-job-env-overrides-default');

    cy.get('[data-test-id="env-select"]').should('have.value', 'e2e-job-env-overrides-default');
  });

  it('should update the query when the job environment changes', () => {
    cy.visit('/commands?job=e2e-job-env-overrides-default');

    cy.get('[data-test-id="env-select"]').select('E2E Default Env Inherited');
    cy.location('search').should('eq', '?job=e2e-default-env-inherited');

    cy.get('[data-test-id="env-select"]').select('No environment');
    cy.location('search').should('eq', '');
  });
});
