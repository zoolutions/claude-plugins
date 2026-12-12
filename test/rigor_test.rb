# frozen_string_literal: true

# ruby test/rigor_test.rb — the flow rigor classifier against throw-away git
# repositories. Stdlib only, like the script.
require "minitest/autorun"
require "fileutils"
require "json"
require "open3"
require "tmpdir"
require_relative "../plugins/flow/skills/lfg/rigor"

class RigorTest < Minitest::Test
  CONFIG = <<~YAML
    version: 1
    default: standard
    critical:
      paths:
        - "app/services/payments/"
        - "db/migrate/**"
        - "app/models/{account,posting}.rb"
      signals:
        - "with_lock"
        - { pattern: "_cents\\\\b", paths: ["app/**"] }
      labels: ["risk:high"]
    light:
      paths:
        - "docs/**"
        - "**/*.md"
        - "config/locales/**/*.{fr,af}.yml"
        - ".i18n-state/"
  YAML

  AGENTS = <<~MD
    # Project

    ## Workflow

    - **Verify:** `bin/check`
    - **Rigor:** `.github/review-rigor.yml`
  MD

  def setup
    @dir = Dir.mktmpdir("rigor")
    git("init", "-q", "-b", "main")
    git("config", "user.email", "test@example.com")
    git("config", "user.name", "Test")
    git("config", "commit.gpgsign", "false")
    write("README.md", "hello\n")
    write("app/services/payments/charge.rb", "class Charge; end\n")
    write("app/models/account.rb", "class Account; end\n")
    write("app/models/user.rb", "class User; end\n")
    write("docs/guide.md", "guide\n")
    write("spec/user_spec.rb", "describe User\n")
    commit("base")
    git("update-ref", "refs/remotes/origin/main", "HEAD")
    git("switch", "-q", "-c", "work")
  end

  def teardown
    FileUtils.rm_rf(@dir)
  end

  def git(*args)
    out, status = Open3.capture2e("git", "-C", @dir, *args)
    raise "git #{args.join(' ')}: #{out}" unless status.success?

    out
  end

  def write(path, text)
    full = File.join(@dir, path)
    FileUtils.mkdir_p(File.dirname(full))
    File.write(full, text)
  end

  def commit(message)
    git("add", "-A")
    git("commit", "-q", "-m", message)
  end

  def configure(config = CONFIG, agents = AGENTS)
    write(".github/review-rigor.yml", config) if config
    write("AGENTS.md", agents) if agents
    commit("configure")
    git("update-ref", "refs/remotes/origin/main", "HEAD")
  end

  def classify(**options)
    FlowRigor.classify(root: @dir, base: "origin/main", **options)
  end

  # --- fallbacks: every unknown state is critical, today's behaviour --------

  def test_no_workflow_line_is_critical_with_a_warning
    configure(CONFIG, "# Project\n\n## Workflow\n\n- **Verify:** `bin/check`\n")
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_equal "fallback", result.reasons.first[:kind]
    assert_match(/no Rigor line/, result.warnings.join)
  end

  def test_no_agents_md_is_critical
    configure(CONFIG, nil)
    write("docs/guide.md", "changed\n")
    assert_equal "critical", classify.tier
  end

  def test_a_named_file_that_does_not_exist_is_critical
    configure(nil, AGENTS)
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_match(/review-rigor\.yml/, result.warnings.join)
  end

  def test_bad_yaml_is_critical
    configure("version: 1\ndefault: [standard\n")
    write("docs/guide.md", "changed\n")
    assert_equal "critical", classify.tier
  end

  def test_an_unknown_tier_word_is_critical
    configure(CONFIG.sub("default: standard", "default: relaxed"))
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_match(/relaxed/, result.warnings.join)
  end

  def test_an_unknown_version_is_critical
    configure(CONFIG.sub("version: 1", "version: 2"))
    write("docs/guide.md", "changed\n")
    assert_equal "critical", classify.tier
  end

  def test_a_bad_regex_is_critical
    configure(CONFIG.sub('"with_lock"', '"with_(lock"'))
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_match(/with_\(lock/, result.warnings.join)
  end

  def test_a_bad_base_is_critical
    configure
    write("docs/guide.md", "changed\n")
    result = FlowRigor.classify(root: @dir, base: "origin/nope")
    assert_equal "critical", result.tier
    assert_match(/origin\/nope/, result.warnings.join)
  end

  def test_an_explicit_config_path_wins_over_agents_md
    configure(CONFIG, nil)
    write("docs/guide.md", "changed\n")
    assert_equal "light", classify(config: File.join(@dir, ".github/review-rigor.yml")).tier
  end

  # --- the configuration comes from the base, so a change cannot pick its gate

  LOOSE = "version: 1\ndefault: light\nlight:\n  paths: [\"**\"]\n"

  def config_reasons(result)
    result.reasons.select { |r| r[:kind] == "config" }
  end

  def test_a_repointed_rigor_line_still_reads_the_base_file
    configure
    write(".github/loose.yml", LOOSE)
    write("AGENTS.md", AGENTS.sub(".github/review-rigor.yml", ".github/loose.yml"))
    write("app/services/payments/charge.rb", "class Charge\n  def call; end\nend\n")
    result = classify
    assert_equal "critical", result.tier
    assert_equal ".github/review-rigor.yml", result.config
    assert_equal "standard", result.default
    assert(result.reasons.any? { |r| r[:kind] == "path" && r[:match] == "app/services/payments/" })
    assert_includes config_reasons(result), { tier: "critical", kind: "config", match: "Rigor line", file: "AGENTS.md" }
  end

  def test_an_edit_to_the_rigor_file_is_critical
    configure
    write(".github/review-rigor.yml", CONFIG.sub("default: standard", "default: light"))
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_equal "standard", result.default
    assert_equal [{ tier: "critical", kind: "config", match: "rigor file", file: ".github/review-rigor.yml" }], config_reasons(result)
  end

  def test_a_renamed_rigor_file_is_critical
    configure
    git("mv", ".github/review-rigor.yml", ".github/rigor.yml")
    result = classify
    assert_equal "critical", result.tier
    assert_equal [{ tier: "critical", kind: "config", match: "rigor file", file: ".github/review-rigor.yml" }], config_reasons(result)
  end

  def test_a_deleted_rigor_file_is_critical
    configure
    git("rm", "-q", ".github/review-rigor.yml")
    assert_equal "critical", classify.tier
  end

  def test_an_edit_to_the_rigor_line_is_critical
    configure
    write("AGENTS.md", AGENTS.sub("`.github/review-rigor.yml`", ".github/review-rigor.yml"))
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_equal [{ tier: "critical", kind: "config", match: "Rigor line", file: "AGENTS.md" }], config_reasons(result)
  end

  def test_removing_the_rigor_line_is_critical
    configure
    write("AGENTS.md", AGENTS.sub("- **Rigor:** `.github/review-rigor.yml`\n", ""))
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_equal "standard", result.default
    assert_equal [{ tier: "critical", kind: "config", match: "Rigor line", file: "AGENTS.md" }], config_reasons(result)
  end

  def test_removing_a_rigor_line_outside_workflow_is_critical
    configure(CONFIG, "#{AGENTS}\n## Notes\n\n- **Rigor:** `.github/old.yml`\n")
    write("AGENTS.md", AGENTS)
    result = classify
    assert_equal "critical", result.tier
    assert_equal [{ tier: "critical", kind: "config", match: "Rigor line", file: "AGENTS.md" }], config_reasons(result)
  end

  def test_moving_the_rigor_line_out_of_workflow_is_critical
    configure
    write("AGENTS.md", AGENTS.sub("## Workflow", "## Flow"))
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_equal [{ tier: "critical", kind: "config", match: "Rigor line", file: "AGENTS.md" }], config_reasons(result)
  end

  def test_since_moving_the_rigor_line_out_of_workflow_is_critical
    sha = validated_sha
    write("AGENTS.md", AGENTS.sub("## Workflow", "## Flow"))
    commit("rename the heading")
    result = classify(since: sha)
    assert_equal "critical", result.tier
    assert_equal [{ tier: "critical", kind: "config", match: "Rigor line", file: "AGENTS.md" }], config_reasons(result)
  end

  def test_an_unrelated_agents_md_edit_is_not_a_config_change
    configure
    write("AGENTS.md", "#{AGENTS}- **Base:** main\n")
    result = classify
    assert_equal "light", result.tier
    assert_empty config_reasons(result)
  end

  def test_no_rigor_line_at_the_base_reads_the_working_tree_with_a_warning
    configure(CONFIG, "# Project\n\n## Workflow\n\n- **Verify:** `bin/check`\n")
    write("AGENTS.md", AGENTS)
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_equal ".github/review-rigor.yml", result.config
    assert_equal "standard", result.default
    assert_match(/no Rigor line in AGENTS\.md at \h+: reading the working tree/, result.warnings.join)
    assert(config_reasons(result).any? { |r| r[:match] == "Rigor line" })

    _, err, = Open3.capture3("ruby", script, "--base", "origin/main", chdir: @dir)
    assert_match(/rigor\.rb: no Rigor line in AGENTS\.md at \h+/, err)
  end

  def test_a_rigor_file_missing_at_the_base_falls_back_without_lowering
    configure(nil, AGENTS)
    write(".github/review-rigor.yml", LOOSE)
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_equal "light", result.default
    assert_match(/review-rigor\.yml is missing at \h+: reading the working tree/, result.warnings.join)
    assert(config_reasons(result).any? { |r| r[:match] == "rigor file" })
  end

  def test_an_ignored_working_tree_rigor_file_never_lowers
    write(".gitignore", ".github/review-rigor.yml\n")
    configure(nil, AGENTS)
    write(".github/review-rigor.yml", LOOSE)
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_equal "light", result.default
    assert_includes config_reasons(result), { tier: "critical", kind: "config", match: "read from the working tree", file: ".github/review-rigor.yml" }
  end

  def test_a_rigor_line_naming_a_path_outside_the_repository_is_critical
    configure(CONFIG, AGENTS.sub("`.github/review-rigor.yml`", "`../review-rigor.yml`"))
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_match(/outside the repository/, result.warnings.join)
  end

  def test_an_absolute_rigor_path_is_critical
    configure(CONFIG, AGENTS.sub("`.github/review-rigor.yml`", "`#{File.join(@dir, '.github/review-rigor.yml')}`"))
    write("docs/guide.md", "changed\n")
    result = classify
    assert_equal "critical", result.tier
    assert_match(/outside the repository/, result.warnings.join)
  end

  def test_a_root_below_the_toplevel_reads_its_own_agents_md_at_the_base
    write("pkg/AGENTS.md", AGENTS.sub(".github/review-rigor.yml", "rigor.yml"))
    write("pkg/rigor.yml", CONFIG)
    commit("pkg")
    git("update-ref", "refs/remotes/origin/main", "HEAD")
    write("pkg/rigor.yml", LOOSE)
    result = classify(root: File.join(@dir, "pkg"))
    assert_equal "critical", result.tier
    assert_equal [{ tier: "critical", kind: "config", match: "rigor file", file: "pkg/rigor.yml" }], config_reasons(result)
  end

  def test_planned_files_still_read_the_working_tree
    configure
    write(".github/review-rigor.yml", "version: 1\ndefault: standard\ncritical:\n  paths: [\"docs/**\"]\n")
    result = classify(files: ["docs/x.md"])
    assert_equal "critical", result.tier
    assert_empty config_reasons(result)
  end

  def test_an_explicit_config_is_read_from_the_working_tree
    configure
    write(".github/review-rigor.yml", "version: 1\ndefault: light\n")
    write("spec/user_spec.rb", "describe User do\nend\n")
    result = classify(config: File.join(@dir, ".github/review-rigor.yml"))
    assert_equal "light", result.tier
    assert_empty config_reasons(result)
  end

  # --- a stacked branch is measured against its parent's branch (#54) --------

  def test_a_stacked_branch_measured_against_its_parent_sees_only_its_own_commits
    configure
    git("switch", "-q", "-c", "parent", "origin/main")
    write("app/services/payments/charge.rb", "class Charge; def call; end; end\n")
    commit("parent")
    git("update-ref", "refs/remotes/origin/parent", "HEAD")
    git("switch", "-q", "-c", "child")
    write("docs/guide.md", "child\n")
    commit("child")

    assert_equal "light", FlowRigor.classify(root: @dir, base: "origin/parent").tier
    assert_equal "critical", classify.tier
  end

  # --- path rules ------------------------------------------------------------

  def test_an_empty_change_is_the_default
    configure
    result = classify
    assert_equal "standard", result.tier
    assert_equal "default", result.reasons.first[:kind]
  end

  def test_a_docs_only_change_is_light
    configure
    write("docs/guide.md", "changed\n")
    write("docs/new/page.md", "new\n")
    assert_equal "light", classify.tier
  end

  def test_light_plus_an_unmatched_file_is_the_default
    configure
    write("docs/guide.md", "changed\n")
    write("spec/user_spec.rb", "describe User do\nend\n")
    assert_equal "standard", classify.tier
  end

  def test_a_critical_path_among_light_files_is_critical
    configure
    write("docs/guide.md", "changed\n")
    write("app/services/payments/charge.rb", "class Charge\n  def call; end\nend\n")
    result = classify
    assert_equal "critical", result.tier
    reason = result.reasons.find { |r| r[:tier] == "critical" }
    assert_equal({ tier: "critical", kind: "path", match: "app/services/payments/", file: "app/services/payments/charge.rb" }, reason)
  end

  def test_a_file_matching_two_tiers_takes_the_higher
    configure(CONFIG.sub('- "docs/**"', "- \"docs/**\"\n    - \"app/services/payments/README.md\""))
    write("app/services/payments/README.md", "notes\n")
    assert_equal "critical", classify.tier
  end

  def test_a_deleted_critical_file_is_critical
    configure
    git("rm", "-q", "app/models/account.rb")
    assert_equal "critical", classify.tier
  end

  def test_a_rename_out_of_a_critical_path_is_critical
    configure
    FileUtils.mkdir_p(File.join(@dir, "lib"))
    git("mv", "app/services/payments/charge.rb", "lib/charge.rb")
    assert_equal "critical", classify.tier
  end

  def test_a_committed_change_counts
    configure
    write("db/migrate/20261104_add.rb", "class Add; end\n")
    commit("migration")
    assert_equal "critical", classify.tier
  end

  def test_an_untracked_file_counts
    configure
    write("db/migrate/20261104_add.rb", "class Add; end\n")
    assert_equal "critical", classify.tier
  end

  def test_glob_forms
    rule = ->(pattern, path) { FlowRigor.glob_match?(pattern, path) }
    assert rule.call("docs/", "docs/a/b.md"), "trailing slash is the whole directory"
    assert rule.call("docs/**", "docs/a/b.md"), "dir/** crosses directories"
    assert rule.call("docs/**", "docs/b.md")
    refute rule.call("docs/**", "docsx/b.md")
    assert rule.call("**/*.md", "README.md"), "**/ matches zero directories"
    assert rule.call("**/*.md", "app/models/MEMORY.md")
    assert rule.call("app/models/{account,posting}.rb", "app/models/posting.rb")
    refute rule.call("app/models/{account,posting}.rb", "app/models/user.rb")
    assert rule.call(".i18n-state/", ".i18n-state/a/b.json"), "dotfiles match"
    assert rule.call("config/deploy*.yml", "config/deploy.ma-staging.yml")
    refute rule.call("config/*.yml", "config/locales/en.yml"), "a single star stays in its directory"
    assert rule.call("app/models/account.rb", "app/models/account.rb"), "an exact path"
  end

  # --- signals and labels ----------------------------------------------------

  def test_an_added_line_matching_a_signal_raises_a_light_change
    configure
    write("docs/guide.md", "call with_lock here\n")
    result = classify
    assert_equal "critical", result.tier
    assert(result.reasons.any? { |r| r[:kind] == "signal" && r[:match] == "with_lock" && r[:file] == "docs/guide.md" })
  end

  def test_a_removed_line_matching_a_signal_does_not_raise
    write("docs/old.md", "with_lock was here\n")
    commit("old")
    configure
    write("docs/old.md", "gone\n")
    assert_equal "light", classify.tier
  end

  def test_a_scoped_signal_outside_its_paths_does_not_raise
    configure
    write("spec/user_spec.rb", "let(:amount_cents) { 100 }\n")
    assert_equal "standard", classify.tier
  end

  def test_a_scoped_signal_inside_its_paths_raises
    configure
    write("app/models/user.rb", "class User\n  attribute :amount_cents\nend\n")
    result = classify
    assert_equal "critical", result.tier
    assert(result.reasons.any? { |r| r[:kind] == "signal" && r[:file] == "app/models/user.rb" })
  end

  def test_a_signal_in_an_untracked_file_raises
    configure
    write("app/models/wallet.rb", "class Wallet\n  def pay = with_lock { }\nend\n")
    assert_equal "critical", classify.tier
  end

  def test_a_signal_in_a_tracked_path_with_a_space_raises
    write("lib/sp ace.rb", "x\n")
    commit("space")
    configure(CONFIG.sub("default: standard", "default: light"))
    write("lib/sp ace.rb", "x\nwith_lock { }\n")
    assert_equal "critical", classify.tier
  end

  def test_a_signal_in_a_tracked_path_with_a_quote_raises
    write("lib/qu\"ote.rb", "x\n")
    commit("quote")
    configure(CONFIG.sub("default: standard", "default: light"))
    write("lib/qu\"ote.rb", "x\nwith_lock { }\n")
    assert_equal "critical", classify.tier
  end

  def test_an_added_line_that_looks_like_a_diff_header_keeps_its_file
    write("docs/notes.md", "start\n")
    commit("notes")
    configure
    write("docs/notes.md", "start\n++ b/lib/other.rb\nwith_lock { }\n")
    result = classify
    assert_equal "critical", result.tier
    assert(result.reasons.any? { |r| r[:kind] == "signal" && r[:file] == "docs/notes.md" })
  end

  def test_latin1_content_is_read_not_a_fallback
    File.binwrite(File.join(@dir, "docs/latin.md"), "caf\xE9\n".b)
    commit("latin")
    configure
    File.binwrite(File.join(@dir, "docs/latin.md"), "caf\xE9 au lait\n".b)
    result = classify
    assert_equal "light", result.tier
    assert_empty result.warnings
  end

  def test_a_path_that_is_not_utf8_is_critical
    configure
    name = "docs/bad\xFF.md".b
    begin
      File.binwrite(File.join(@dir.b, name), "x\n")
    rescue SystemCallError
      skip "this filesystem refuses non-UTF-8 names"
    end
    assert_equal "critical", classify.tier
  end

  def test_a_root_below_the_toplevel_still_sees_every_signal
    configure
    write("app/models/user.rb", "class User\n  def pay = with_lock { }\nend\n")
    write("db/migrate/20261104_add.rb", "class Add; end\n")
    result = classify(root: File.join(@dir, "docs"), config: File.join(@dir, ".github/review-rigor.yml"))
    assert_equal "critical", result.tier
    assert(result.reasons.any? { |r| r[:kind] == "signal" && r[:file] == "app/models/user.rb" })
    assert(result.reasons.any? { |r| r[:kind] == "path" && r[:file] == "db/migrate/20261104_add.rb" })
  end

  def test_a_pure_rename_adds_no_lines
    write("docs/old.md", "uses with_lock\n")
    commit("old")
    configure
    git("mv", "docs/old.md", "docs/new.md")
    assert_equal "light", classify.tier
  end

  def test_a_rename_with_an_edit_sees_the_added_line
    write("docs/old.md", "one\ntwo\nthree\nfour\nfive\n")
    commit("old")
    configure
    git("mv", "docs/old.md", "docs/new.md")
    write("docs/new.md", "one\ntwo\nthree\nfour\nfive\nwith_lock\n")
    result = classify
    assert_equal "critical", result.tier
    assert(result.reasons.any? { |r| r[:kind] == "signal" && r[:file] == "docs/new.md" })
  end

  def test_an_untracked_text_file_too_large_to_search_is_critical
    configure
    write("docs/huge.md", "x\n" * (FlowRigor::MAX_UNTRACKED_BYTES / 2 + 1))
    result = classify
    assert_equal "critical", result.tier
    assert(result.reasons.any? { |r| r[:kind] == "unscanned" && r[:file] == "docs/huge.md" })
  end

  def test_a_large_untracked_binary_is_not_searched_and_not_raised
    configure
    File.binwrite(File.join(@dir, "docs/image.png"), "\x89PNG\0".b + ("x" * (FlowRigor::MAX_UNTRACKED_BYTES + 10)))
    assert_equal "light", classify.tier
  end

  def test_a_label_raises
    configure
    write("docs/guide.md", "changed\n")
    result = classify(labels: %w[docs risk:high])
    assert_equal "critical", result.tier
    assert(result.reasons.any? { |r| r[:kind] == "label" && r[:match] == "risk:high" })
  end

  def test_an_unrelated_label_does_not_raise
    configure
    write("docs/guide.md", "changed\n")
    assert_equal "light", classify(labels: %w[docs]).tier
  end

  # --- planned files (no diff yet) ------------------------------------------

  def test_files_from_a_list
    configure
    assert_equal "critical", classify(files: ["docs/x.md", "app/services/payments/refund.rb"]).tier
    assert_equal "light", classify(files: ["docs/x.md"]).tier
    assert_equal "standard", classify(files: []).tier
  end

  def test_files_from_a_list_check_no_signals
    configure
    result = classify(files: ["docs/x.md"])
    assert_match(/signals not checked/, result.warnings.join)
  end

  # --- since a validated sha (finish-prs: did this PR's own code change?) ----

  def validated_sha
    configure
    write("spec/user_spec.rb", "describe User do\nend\n")
    commit("work")
    git("rev-parse", "HEAD").strip
  end

  def test_since_with_no_new_commits_is_light
    sha = validated_sha
    result = classify(since: sha)
    assert_equal "light", result.tier
    assert_equal "none", result.reasons.first[:kind]
  end

  def test_since_a_docs_commit_is_light
    sha = validated_sha
    write("docs/guide.md", "changed\n")
    commit("docs")
    assert_equal "light", classify(since: sha).tier
  end

  def test_since_a_signal_added_in_a_light_path_is_critical
    sha = validated_sha
    write("docs/guide.md", "now with_lock\n")
    commit("docs with a signal")
    assert_equal "critical", classify(since: sha).tier
  end

  def test_since_a_rename_out_of_a_critical_path_is_critical
    sha = validated_sha
    FileUtils.mkdir_p(File.join(@dir, "lib"))
    git("mv", "app/services/payments/charge.rb", "lib/charge.rb")
    commit("move")
    assert_equal "critical", classify(since: sha).tier
  end

  def test_since_a_signal_in_a_path_with_a_space_is_critical
    write("docs/sp ace.md", "x\n")
    sha = validated_sha
    write("docs/sp ace.md", "x\nwith_lock\n")
    commit("space")
    assert_equal "critical", classify(since: sha).tier
  end

  def test_since_a_merge_of_main_does_not_count
    sha = validated_sha
    git("switch", "-q", "main")
    write("db/migrate/20261104_main.rb", "class Main; end\n")
    commit("main moved")
    git("switch", "-q", "work")
    git("merge", "-q", "--no-ff", "--no-edit", "main")
    assert_equal "light", classify(since: sha).tier
  end

  def test_since_counts_each_own_commit_after_a_merge
    sha = validated_sha
    git("switch", "-q", "main")
    write("README.md", "main\n")
    commit("main moved")
    git("switch", "-q", "work")
    git("merge", "-q", "--no-ff", "--no-edit", "main")
    write("app/models/account.rb", "class Account\n  def x; end\nend\n")
    commit("own work")
    assert_equal "critical", classify(since: sha).tier
  end

  def test_since_ignores_labels
    sha = validated_sha
    assert_equal "light", classify(since: sha, labels: ["risk:high"]).tier
  end

  def test_since_an_unknown_sha_is_critical
    validated_sha
    result = classify(since: "deadbeef")
    assert_equal "critical", result.tier
    assert_match(/deadbeef/, result.warnings.join)
  end

  def test_since_reads_the_configuration_at_the_validated_sha
    configure
    write(".github/review-rigor.yml", "version: 1\ndefault: standard\ncritical:\n  paths: [\"docs/**\"]\n")
    commit("docs are critical now")
    sha = git("rev-parse", "HEAD").strip
    write("docs/guide.md", "changed\n")
    git("add", "docs/guide.md")
    git("commit", "-q", "-m", "docs")
    write(".github/review-rigor.yml", CONFIG)
    result = classify(since: sha)
    assert_equal "critical", result.tier
    assert(result.reasons.any? { |r| r[:kind] == "path" && r[:match] == "docs/**" && r[:tier] == "critical" })
    assert_empty config_reasons(result)
  end

  def test_since_an_edit_to_the_rigor_file_is_critical
    sha = validated_sha
    write(".github/review-rigor.yml", CONFIG.sub("default: standard", "default: light"))
    commit("loosen")
    result = classify(since: sha)
    assert_equal "critical", result.tier
    assert_equal "standard", result.default
    assert_equal [{ tier: "critical", kind: "config", match: "rigor file", file: ".github/review-rigor.yml" }], config_reasons(result)
  end

  def test_since_on_the_command_line
    sha = validated_sha
    write("app/models/account.rb", "class Account\n  def y; end\nend\n")
    commit("own")
    out, = Open3.capture3("ruby", script, "--since", sha, chdir: @dir)
    assert_equal "critical\n", out
    _, err, status = Open3.capture3("ruby", script, "--since", sha, "--files", "-", chdir: @dir, stdin_data: "")
    assert_equal 2, status.exitstatus
    assert_match(/usage/i, err)
  end

  # --- output ----------------------------------------------------------------

  def test_summary_line
    configure
    write("app/services/payments/charge.rb", "class Charge\n  def call; end\nend\n")
    result = classify
    assert_equal "Rigor: critical — path app/services/payments/ (app/services/payments/charge.rb)", FlowRigor.summary(result)
  end

  def test_summary_counts_the_rest
    configure
    write("app/services/payments/a.rb", "a\n")
    write("app/services/payments/b.rb", "b\n")
    write("app/services/payments/c.rb", "c\n")
    write("app/services/payments/d.rb", "d\n")
    assert_match(/\+2 more\z/, FlowRigor.summary(classify))
  end

  def test_summary_of_a_fallback_names_why
    configure(CONFIG, "# no workflow\n")
    assert_match(/\ARigor: critical — fallback: no Rigor line/, FlowRigor.summary(classify))
  end

  def test_the_command_line
    configure
    write("docs/guide.md", "changed\n")
    out, err, status = Open3.capture3("ruby", script, "--base", "origin/main", chdir: @dir)
    assert status.success?, err
    assert_equal "light\n", out

    out, = Open3.capture3("ruby", script, "--base", "origin/main", "--json", "--labels", "risk:high", chdir: @dir)
    data = JSON.parse(out)
    assert_equal "critical", data["tier"]
    assert_equal "standard", data["default"]
    assert(data["reasons"].any? { |r| r["kind"] == "label" })

    out, = Open3.capture3("ruby", script, "--files", "-", chdir: @dir, stdin_data: "app/models/posting.rb\n")
    assert_equal "critical\n", out

    out, = Open3.capture3("ruby", script, "--base", "origin/main", "--summary", chdir: @dir)
    assert_equal "Rigor: light — path docs/** (docs/guide.md)\n", out
  end

  def test_files_from_stdin_keep_their_spaces
    configure
    out, = Open3.capture3("ruby", script, "--files", "-", "--json", chdir: @dir, stdin_data: "docs/a.md \n\n")
    files = JSON.parse(out)["reasons"].map { |r| r["file"] }
    assert_equal ["docs/a.md "], files
  end

  def test_an_argument_that_is_not_utf8_prints_critical
    configure
    out, err, status = Open3.capture3({ "LC_ALL" => "en_US.UTF-8", "LANG" => "en_US.UTF-8" }, "ruby", script, "--base", "origin/\xFF".b, chdir: @dir)
    assert_equal 0, status.exitstatus
    assert_equal "critical\n", out
  end

  def test_an_unknown_flag_is_a_usage_error
    _, err, status = Open3.capture3("ruby", script, "--nope", chdir: @dir)
    assert_equal 2, status.exitstatus
    assert_match(/usage/i, err)
  end

  def test_outside_a_repository_prints_critical_and_exits_zero
    out, _, status = Open3.capture3("ruby", script, "--base", "origin/main", chdir: Dir.tmpdir)
    assert status.success?
    assert_equal "critical\n", out
  end

  def script
    File.expand_path("../plugins/flow/skills/lfg/rigor.rb", __dir__)
  end
end
