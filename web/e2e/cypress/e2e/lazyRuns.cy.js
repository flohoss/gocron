describe('Lazy-loaded older runs', () => {
  const jobName = 'E2E Older Runs';

  it('should load older runs when scrolling to the top and keep the visible run in place', () => {
    cy.visit('/');
    cy.contains('[data-test-id="job-link"]', jobName).click();

    for (let i = 0; i < 6; i++) {
      cy.get('[data-test-id="run-button"]').should('not.be.disabled').click();
      cy.contains('code', 'Job finished', { timeout: 15000 }).should('exist');
    }

    cy.intercept('GET', '/api/runs/*', (req) => {
      req.continue((res) => {
        if (req.query.before) res.delay = 1000;
      });
    }).as('runs');

    cy.reload();
    cy.wait('@runs').then(({ request, response }) => {
      expect(request.query).to.not.have.property('before');
      expect(response.statusCode).to.eq(200);
      expect(response.body).to.have.length(5);
    });

    cy.get('[data-run-id]').should('have.length', 5);

    cy.get('[data-test-id="command-scroll"]').then(($container) => {
      const container = $container[0];
      expect(container.scrollHeight).to.be.greaterThan(container.clientHeight);

      cy.wrap(container).scrollTo('top');

      cy.get('[data-run-id]').then(($runs) => {
        const anchor = $runs[0];
        const anchorId = anchor.getAttribute('data-run-id');
        const anchorOffset = anchor.getBoundingClientRect().top - container.getBoundingClientRect().top;

        cy.wait('@runs').then(({ request, response }) => {
          expect(request.query).to.have.property('before');
          expect(response.statusCode).to.eq(200);
          expect(response.body.length).to.be.greaterThan(0);
          expect(response.body.length).to.be.at.most(5);
        });

        cy.get('[data-run-id]').should('have.length.greaterThan', 5);
        cy.get(`[data-run-id="${anchorId}"]`).then(($anchor) => {
          const restoredOffset = $anchor[0].getBoundingClientRect().top - container.getBoundingClientRect().top;
          expect(Math.abs(restoredOffset - anchorOffset)).to.be.lessThan(5);
        });
        cy.then(() => {
          expect(container.scrollTop).to.be.greaterThan(0);
        });
      });
    });
  });

  it('should stop checking once the backend returns no older runs', () => {
    cy.visit('/');
    cy.contains('[data-test-id="job-link"]', jobName).click();

    cy.intercept('GET', '/api/runs/*').as('runs');
    cy.reload();
    cy.wait('@runs');

    cy.get('[data-run-id]').then(($runs) => {
      const loadedCount = $runs.length;

      cy.intercept('GET', '/api/runs/*', { statusCode: 200, body: [], delay: 500 }).as('emptyRuns');
      cy.get('[data-test-id="command-scroll"]').scrollTo('top');

      cy.get('[data-test-id="older-runs-loading"]').should('not.exist');
      cy.wait('@emptyRuns').then(({ request }) => {
        expect(request.query).to.have.property('before');
      });
      cy.get('[data-test-id="load-older-runs"]').should('not.exist');
      cy.get('[data-test-id="no-older-runs"]').should('be.visible');
      cy.get('[data-run-id]').should('have.length', loadedCount);

      // Scrolling away and back must not ask the backend again.
      cy.get('[data-test-id="command-scroll"]').scrollTo('bottom');
      cy.get('[data-test-id="command-scroll"]').scrollTo('top');
      cy.wait(500);
      cy.get('@emptyRuns.all').should('have.length', 1);
    });
  });

  it('should stop checking after a short page reveals the oldest run', () => {
    cy.visit('/');
    cy.contains('[data-test-id="job-link"]', jobName).click();

    const shortPage = [
      {
        id: 9001,
        job_name: jobName,
        status_id: 3,
        start_time_unix: 9001,
        start_time: '2026-01-01 00:00:01',
        end_time: '2026-01-01 00:00:02',
        duration: '1s',
        logs: [],
      },
      {
        id: 9002,
        job_name: jobName,
        status_id: 3,
        start_time_unix: 9002,
        start_time: '2026-01-01 00:00:03',
        end_time: '2026-01-01 00:00:04',
        duration: '1s',
        logs: [],
      },
    ];
    cy.intercept('GET', '/api/runs/*', { statusCode: 200, body: shortPage }).as('shortRuns');

    cy.reload();
    cy.wait('@shortRuns');
    cy.get('[data-test-id="load-older-runs"]').should('not.exist');
    cy.get('[data-test-id="no-older-runs"]').should('be.visible');
  });
});
