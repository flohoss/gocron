describe('Parallel buckets', () => {
  it('should list configured buckets in the select modal', () => {
    cy.visit('/');

    cy.get('[data-test-id="select-button"]').click();
    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Parallel Bucket"]')
      .should('be.visible')
      .and('have.attr', 'data-bucket-checked', 'true')
      .and('contain', 'E2E Parallel Bucket');
    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Shared Bucket"]')
      .should('be.visible')
      .and('have.attr', 'data-bucket-checked', 'true')
      .and('contain', 'E2E Shared Bucket');

    cy.get('form.modal-backdrop button').click({ force: true });
  });

  it('should allow a job in multiple buckets', () => {
    cy.visit('/');

    cy.get('[data-test-id="select-button"]').click();
    cy.contains('button', 'No Jobs').click();

    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Shared Bucket"]').should('be.enabled').click();
    cy.get('[data-test-job="E2E Parallel One"] input[type="checkbox"]').should('be.checked');
    cy.get('[data-test-job="E2E Shared Job"] input[type="checkbox"]').should('be.checked');
    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Shared Bucket"]').should('have.attr', 'data-bucket-checked', 'true');
    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Parallel Bucket"]').should('have.attr', 'data-bucket-checked', 'false');

    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Parallel Bucket"]').should('be.enabled').click();
    cy.get('[data-test-job="E2E Parallel One"] input[type="checkbox"]').should('be.checked');
    cy.get('[data-test-job="E2E Parallel Two"] input[type="checkbox"]').should('be.checked');
    cy.get('[data-test-job="E2E Shared Job"] input[type="checkbox"]').should('not.be.checked');

    cy.contains('button', 'All Jobs').click();
    cy.get('form.modal-backdrop button').click({ force: true });
  });

  it('should select only the jobs in a bucket with one request', () => {
    cy.visit('/');
    cy.intercept('PUT', '/api/jobs').as('changeJobs');

    cy.get('[data-test-id="select-button"]').click();
    cy.contains('button', 'No Jobs').click();
    cy.wait('@changeJobs');

    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Parallel Bucket"]').should('be.enabled').click();
    cy.wait('@changeJobs')
      .its('request.body')
      .should('deep.equal', [
        { name: 'E2E Parallel One', disabled: false },
        { name: 'E2E Parallel Two', disabled: false },
      ]);
    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Parallel Bucket"]').should('have.attr', 'data-bucket-checked', 'true');
    cy.get('[data-test-job="E2E Parallel One"] input[type="checkbox"]').should('be.checked');
    cy.get('[data-test-job="E2E Parallel Two"] input[type="checkbox"]').should('be.checked');
    cy.get('[data-test-job="E2E Running State"] input[type="checkbox"]').should('not.be.checked');

    // Clicking again is idempotent: the bucket jobs stay enabled and no change is sent.
    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Parallel Bucket"]').should('be.enabled').click();
    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Parallel Bucket"]').should('have.attr', 'data-bucket-checked', 'true');
    cy.get('[data-test-job="E2E Parallel One"] input[type="checkbox"]').should('be.checked');
    cy.get('[data-test-job="E2E Parallel Two"] input[type="checkbox"]').should('be.checked');
    cy.get('[data-test-job="E2E Running State"] input[type="checkbox"]').should('not.be.checked');

    cy.contains('button', 'All Jobs').click();
    cy.wait('@changeJobs');
    cy.get('form.modal-backdrop button').click({ force: true });
  });

  it('should run jobs in a parallel bucket concurrently', () => {
    // E2E Parallel One waits for a marker that E2E Parallel Two creates only
    // after a delay. Running them sequentially would time out Parallel One.
    cy.visit('/');

    cy.get('[data-test-id="select-button"]').click();
    cy.contains('button', 'No Jobs').click();
    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Parallel Bucket"]').should('be.enabled').click();
    cy.get('[data-test-id="bucket-toggle"][data-test-bucket="E2E Parallel Bucket"]').should('have.attr', 'data-bucket-checked', 'true');
    cy.get('form.modal-backdrop button').click({ force: true });

    cy.get('[data-test-id="run-button"]').should('not.be.disabled').click();

    cy.contains('[data-test-id="job-link"]', 'E2E Parallel One').click();
    cy.contains('code', 'parallel one ran concurrently', { timeout: 15000 }).should('exist');
    cy.contains('code', 'Job finished', { timeout: 15000 }).should('exist');
    cy.get('[data-test-id="back-button"]').click();

    cy.contains('[data-test-id="job-link"]', 'E2E Parallel Two').click();
    cy.contains('code', 'parallel two ran concurrently', { timeout: 15000 }).should('exist');
    cy.contains('code', 'Job finished', { timeout: 15000 }).should('exist');
    cy.get('[data-test-id="back-button"]').click();

    cy.get('[data-test-id="select-button"]').click();
    cy.contains('button', 'All Jobs').click();
    cy.get('form.modal-backdrop button').click({ force: true });
  });
});
