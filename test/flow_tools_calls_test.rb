# frozen_string_literal: true

# ruby test/flow_tools_calls_test.rb — every skill runs a plugin tool as
# `flow-tools <tool> …` (#66), never `ruby <path>/<tool>.rb`, so porting a
# tool from Ruby to Go never edits skill text again. The launcher in bin/
# picks the binary or the Ruby script behind the one call form.
require "minitest/autorun"

class FlowToolsCallsTest < Minitest::Test
  FLOW = File.expand_path("../plugins/flow", __dir__)
  TOOLS = %w[effort budget load rigor snapshot worktrees].freeze
  SCRIPT = /\b(#{TOOLS.join("|")})\.rb\b/

  def markdown
    Dir.glob(File.join(FLOW, "**", "*.md")).sort
  end

  def lines
    markdown.flat_map do |path|
      File.readlines(path, encoding: "UTF-8").each_with_index.map do |line, i|
        ["#{path.delete_prefix("#{FLOW}/")}:#{i + 1}", line]
      end
    end
  end

  def skill(name)
    File.read(File.join(FLOW, "skills", name, "SKILL.md"), encoding: "UTF-8")
  end

  def offending(pattern)
    lines.select { |_, line| line.match?(pattern) }.map { |where, line| "#{where}: #{line.strip}" }
  end

  def test_the_markdown_is_found
    assert_operator markdown.size, :>=, 10
    assert_includes markdown, File.join(FLOW, "CHECKOUTS.md")
    assert_includes markdown, File.join(FLOW, "agents", "fable-validator.md")
  end

  def test_no_markdown_runs_a_ruby_script
    assert_empty offending(/ruby \S*\.rb/)
    assert_empty offending(/ruby \$\{CLAUDE_PLUGIN_ROOT\}/)
    assert_empty offending(/Bash\(ruby/)
  end

  def test_no_markdown_names_a_tool_by_its_script
    assert_empty offending(SCRIPT)
  end

  def test_every_flow_tools_call_names_a_tool_of_the_launcher
    named = lines.flat_map { |where, line| line.scan(/flow-tools ([a-z][\w-]*)/).flatten.map { |tool| [where, tool] } }

    refute_empty named
    assert_empty named.reject { |_, tool| TOOLS.include?(tool) }.map { |where, tool| "#{where}: flow-tools #{tool}" }
  end

  # The launcher's usage line is the list the skills may call.
  def test_the_tools_are_the_launchers
    usage = IO.popen(["sh", File.join(FLOW, "bin", "flow-tools"), "--help"], &:read)

    assert_includes usage, "tools: #{TOOLS.join(" ")}"
  end

  def test_the_worktrees_skill_allows_only_the_launcher
    text = skill("worktrees")

    assert_match(/^allowed-tools: Bash\(flow-tools:\*\), Read$/, text)
    assert_includes text, "flow-tools worktrees $ARGUMENTS"
  end

  def test_lfg_and_follow_through_check_the_load_and_the_budget
    lfg = skill("lfg")
    follow = skill("follow-through")

    assert_includes lfg, "flow-tools load"
    assert_includes lfg, "flow-tools budget --issue <n>"
    assert_includes follow, "flow-tools load"
    assert_includes follow, "flow-tools worktrees --json"
  end

  # A missing command exits 127, not 3: the load check stays fail-open.
  def test_the_load_check_stays_fail_open_without_the_launcher
    assert_match(/Any exit but 3 \(no `flow-tools` on `PATH`, a crash\) counts as ok/, skill("lfg"))
    assert_match(/no\s+`flow-tools` on `PATH`, a crash\) → spawn/, skill("follow-through"))
  end

  # The README's examples are pasted into a person's terminal, where bin/ is
  # not on PATH.
  def test_the_readme_says_how_to_run_a_tool_outside_claude_code
    readme = File.read(File.join(FLOW, "README.md"), encoding: "UTF-8").gsub(/\s+/, " ")

    assert_includes readme, "In your own terminal `bin/` is not on `PATH`"
    assert_includes readme, "`<the plugin's directory>/bin/flow-tools …`"
  end

  def test_effort_runs_from_the_checkout
    text = skill("effort")

    assert_includes text, "`flow-tools effort <arguments>` from the repository's checkout"
    refute_match(/Ruby ≥/, text)
  end
end
