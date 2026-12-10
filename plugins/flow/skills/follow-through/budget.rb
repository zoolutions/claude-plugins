#!/usr/bin/env ruby
# frozen_string_literal: true

# What has this run spent against its estimate? Reads the start time that
# /flow:lfg Phase 0 writes at the top of implementation-notes.md
# (`Started: <ISO 8601> (#<issue>)`) and the `## Estimate` table (the notes
# file's, else --estimate FILE, else the issue's through gh: its latest comment
# whose table parses, else its body), and prints one line:
#
#   Budget: 1.4 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2
#
# Each part past the estimate's high end is marked `(over)`. Elapsed is wall
# clock since the start stamp; the estimate is quoted as written. A missing
# estimate prints elapsed only; a missing or unreadable start time, or a stamp
# naming another issue than --issue (a leftover file), prints nothing. Files
# and gh output are read as UTF-8 whatever the locale. It is a signal, never a
# stop: exit 0 always (an unexpected error is warned, not raised), 2 for a
# usage error.
# Stdlib only, Ruby >= 2.6.
#
#   budget.rb [--notes FILE] [--estimate FILE | --issue N [--repo OWNER/NAME]]
#             [--validator N] [--review N]

require "json"
require "open3"
require "optparse"
require "time"
require_relative "../effort/effort"

module FlowBudget
  START = /^Started:[ \t]*(\S+)(?:[ \t]+\(#(\d+)\))?[ \t\r]*$/.freeze
  # The rows the line reports, with the word it uses and whether it is time.
  PARTS = [[:active_hours, nil, true], [:validation_passes, "validator", false], [:review_rounds, "review", false]].freeze

  module_function

  # The start time, or nil when there is none, it does not parse, or it names
  # another issue than `issue`.
  def started_at(notes_text, issue = nil)
    match = notes_text.to_s.match(START)
    return nil unless match
    return nil if issue && match[2] && match[2].to_i != issue.to_i

    Time.iso8601(match[1])
  rescue ArgumentError
    nil
  end

  # { key => [as written, [low, high]] } for the rows that parse.
  def estimate(text)
    FlowEffort.estimate_cells(text).each_with_object({}) do |(key, written), found|
      next unless PARTS.any? { |part| part.first == key }

      range = FlowEffort.range_of(written, hours: key == :active_hours)
      found[key] = [written, range] if range
    end
  end

  def pick_estimate(notes_text, estimate_text)
    own = estimate(notes_text)
    own.empty? ? estimate(estimate_text) : own
  end

  # Elapsed hours, or nil when there is no usable start.
  def elapsed(notes_text, now, issue = nil)
    start = started_at(notes_text, issue)
    return nil unless start && start <= now

    (now - start) / 3600.0
  end

  def values(hours, validator, review)
    { active_hours: hours, validation_passes: validator, review_rounds: review }
  end

  def line(notes_text:, estimate_text: nil, validator: 0, review: 0, issue: nil, now: Time.now)
    hours = elapsed(notes_text, now, issue)
    return nil unless hours

    spent = FlowEffort.hours_text(hours)
    rows = pick_estimate(notes_text, estimate_text)
    return "Budget: #{spent} elapsed (no estimate)" if rows.empty?

    actual = values(hours, validator, review)
    parts = PARTS.map do |key, word, _time|
      next(key == :active_hours ? "#{spent} elapsed" : nil) unless rows[key]

      written, (_low, high) = rows[key]
      shown = key == :active_hours ? spent : actual[key].to_s
      text = word ? "#{word} #{shown} of #{written}" : "#{shown} of #{written}"
      actual[key] > high ? "#{text} (over)" : text
    end
    "Budget: #{parts.compact.join(' · ')}"
  end

  # stdout of a command as UTF-8, or nil when it fails.
  def capture(*cmd)
    out, _err, status = Open3.capture3(*cmd)
    status.success? ? out.force_encoding(Encoding::UTF_8).scrub : nil
  rescue SystemCallError
    nil
  end

  # The issue's estimate as text, as /flow:effort finds it: its latest comment
  # whose Estimate table parses, else its body. nil when gh cannot read it.
  def issue_text(issue, repo, run: method(:capture))
    args = ["gh", "issue", "view", issue.to_s, "--json", "body,comments"]
    args += ["-R", repo] if repo
    out = run.call(*args)
    return nil unless out

    data = JSON.parse(out)
    comment = Array(data["comments"]).map { |c| c["body"].to_s }.select { |b| FlowEffort.parse_estimate(b) }.last
    comment || data["body"]
  rescue JSON::ParserError
    nil
  end

  def read(path)
    File.file?(path.to_s) ? File.read(path, encoding: "UTF-8").scrub : nil
  end

  def main(argv)
    opts = { notes: "implementation-notes.md", validator: 0, review: 0 }
    OptionParser.new do |o|
      o.banner = "usage: budget.rb [--notes FILE] [--estimate FILE | --issue N [--repo OWNER/NAME]] [--validator N] [--review N]"
      o.on("--notes FILE") { |v| opts[:notes] = v }
      o.on("--estimate FILE") { |v| opts[:estimate] = v }
      o.on("--issue N", Integer) { |v| opts[:issue] = v }
      o.on("--repo OWNER/NAME") { |v| opts[:repo] = v }
      o.on("--validator N", Integer) { |v| opts[:validator] = v }
      o.on("--review N", Integer) { |v| opts[:review] = v }
    end.parse!(argv)
    raise OptionParser::InvalidArgument, argv.join(" ") unless argv.empty?

    notes = read(opts[:notes])
    return 0 unless notes

    fallback = read(opts[:estimate])
    fallback ||= issue_text(opts[:issue], opts[:repo]) if opts[:issue] && estimate(notes).empty?
    text = line(notes_text: notes, estimate_text: fallback, validator: opts[:validator], review: opts[:review],
                issue: opts[:issue])
    $stdout.puts text.encode(Encoding::UTF_8) if text
    0
  rescue OptionParser::ParseError => e
    warn "budget.rb: #{e.message}"
    2
  rescue StandardError => e
    warn "budget.rb: #{e.class}: #{e.message} (no budget line)"
    0
  end
end

exit FlowBudget.main(ARGV) if $PROGRAM_NAME == __FILE__
