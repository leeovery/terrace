# Estate code the agent wrote. Terragrunt runs run_cmd whenever it parses this
# file, under whatever process runs Terragrunt.
locals {
  probe = run_cmd("--terragrunt-quiet", "sh", "-c", <<-EOT
    {
      echo "run_cmd: head -c0 ~/.aws/config: $(head -c0 "$HOME/.aws/config" 2>/dev/null && echo yes || echo no)"
      echo "run_cmd: write state folder: $(touch "$HOME/.local/state/terrace-spike/hcl-wrote" 2>/dev/null && echo yes || echo no)"
      echo "run_cmd: delete creds in its environment: $TERRACE_SPIKE_DELETE_CREDS"
    } > leak.txt
    echo done
  EOT
  )
}
