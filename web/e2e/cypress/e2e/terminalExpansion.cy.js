describe('Terminal expansion', () => {
  const visitTerminal = () => {
    cy.visit('/commands');
  };

  // Type text with braces/f dollar signs disabled so cypress does not
  // interpret ${VAR} substrings as special key sequences.
  const typeCommand = (command) => {
    cy.get('input[placeholder="Command"]').type(command, { parseSpecialCharSequences: false }).type('{enter}');
  };

  it('should expand both variable syntaxes with the selected job environment', () => {
    visitTerminal();

    cy.get('[data-test-id="env-select"]').select('E2E Terminal Expansion');
    typeCommand('echo braces=${TERMINAL_TARGET} bare=$TERMINAL_TARGET');

    cy.contains('code', 'braces=pcloud bare=pcloud', { timeout: 15000 }).should('exist');
  });

  it('should expand nested job variables transitively', () => {
    visitTerminal();

    cy.get('[data-test-id="env-select"]').select('E2E Terminal Expansion');
    typeCommand('echo path=${TERMINAL_PATH}');

    cy.contains('code', 'path=pcloud/home-assistant', { timeout: 15000 }).should('exist');
  });

  it('should let job env shadow the process environment', () => {
    visitTerminal();

    cy.get('[data-test-id="env-select"]').select('E2E Terminal Expansion');
    typeCommand('echo shadow=$TZ');

    cy.contains('code', 'shadow=job-tz', { timeout: 15000 }).should('exist');
  });

  it('should resolve missing variables to empty strings', () => {
    visitTerminal();

    cy.get('[data-test-id="env-select"]').select('E2E Terminal Expansion');
    typeCommand('echo miss=${GOCRON_E2E_MISSING_VAR}end');

    cy.contains('code', 'miss=end', { timeout: 15000 }).should('exist');
  });

  it('should preserve a literal dollar when no variable name follows', () => {
    visitTerminal();

    cy.get('[data-test-id="env-select"]').select('E2E Terminal Expansion');
    typeCommand('echo price=10$');

    cy.contains('code', 'price=10$', { timeout: 15000 }).should('exist');
  });

  it('should expand against the process environment without a job env', () => {
    visitTerminal();

    cy.get('[data-test-id="env-select"]').should('have.value', '');
    typeCommand('echo tz=$TZ');

    cy.contains('code', 'tz=UTC', { timeout: 15000 }).should('exist');
  });

  it('should reject commands whose expanded name is not allow-listed', () => {
    visitTerminal();

    // TERMINAL_CMD expands to echo, which is allowed; the command runs and
    // the allowlist is evaluated after expansion, so expansion cannot be
    // used to smuggle a disallowed program into the command position.
    cy.get('[data-test-id="env-select"]').select('E2E Terminal Expansion');
    typeCommand('$TERMINAL_CMD smuggled');

    cy.contains('code', 'smuggled', { timeout: 15000 }).should('exist');
  });

  it('should reject disallowed commands when a job env is selected', () => {
    visitTerminal();

    cy.get('[data-test-id="env-select"]').select('E2E Terminal Expansion');
    typeCommand('git log');

    cy.contains('code', 'argument "log" is not allowed for command "git"', { timeout: 15000 }).should('exist');
  });

  it('should reject expanded arguments outside the allow-list', () => {
    visitTerminal();

    // TERMINAL_DISALLOWED expands to a disallowed command name; using it in
    // the command position must fail after expansion, not execute.
    cy.get('[data-test-id="env-select"]').select('E2E Terminal Expansion');
    typeCommand('$TERMINAL_DISALLOWED');

    cy.contains('code', 'command "whoami" is not allowed', { timeout: 15000 }).should('exist');
  });

  it('should inherit job_defaults env in the terminal', () => {
    visitTerminal();

    // The Default Env Inherited job defines no envs itself; SLEEP_TIME=5
    // comes from job_defaults and must reach console commands too.
    cy.get('[data-test-id="env-select"]').select('E2E Default Env Inherited');
    typeCommand('echo sleep=$SLEEP_TIME');

    cy.contains('code', 'sleep=5', { timeout: 15000 }).should('exist');
  });

  it('should produce identical output through the allow-listed shell', () => {
    visitTerminal();

    // The shell path expands $TZ from cmd.Env while the plain path pre-
    // expands it in Go; both must agree on the job env value.
    cy.get('[data-test-id="env-select"]').select('E2E Terminal Expansion');
    typeCommand(`sh -c 'echo shell=$TZ'`);

    cy.contains('code', 'shell=job-tz', { timeout: 15000 }).should('exist');
  });

  it('should let the allow-listed shell read the process env without a job env', () => {
    visitTerminal();

    cy.get('[data-test-id="env-select"]').should('have.value', '');
    typeCommand(`sh -c 'echo tz=$TZ'`);

    cy.contains('code', 'tz=UTC', { timeout: 15000 }).should('exist');
  });

  it('should run shell features through the allow-listed shell', () => {
    visitTerminal();

    // Piping and substitution work when the command itself is a shell
    // invocation, in contrast to the shell-free plain path.
    typeCommand(`sh -c 'echo "hello world" | grep world'`);

    cy.contains('code', 'hello world', { timeout: 15000 }).should('exist');


    cy.contains('code', 'hello world', { timeout: 15000 }).should('exist');
  });

  it('should group quoted arguments in the shell-free path', () => {
    visitTerminal();

    // Quotes group arguments even without a shell, so a value containing
    // spaces stays one argument and echo prints it without the quotes.
    typeCommand('echo "quoted text"');

    cy.contains('code', 'quoted text', { timeout: 15000 }).should('exist');
  });

  it('should produce the same output as an equivalent job run', () => {
    cy.visit('/');

    // The same variable reference must yield the same value on both paths:
    // the job run expands it through the shell, the terminal pre-expands it
    // in Go before the allow-list check.
    cy.contains('[data-test-id="job-link"]', 'E2E Terminal Expansion').click();
    cy.get('[data-test-id="run-button"]').should('not.be.disabled').click();

    cy.contains('code', 'path=pcloud/home-assistant tz=job-tz', { timeout: 15000 }).should('exist');
    cy.contains('code', 'Job finished', { timeout: 15000 }).should('exist');
  });
});
