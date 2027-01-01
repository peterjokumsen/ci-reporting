package release

import (
	"context"
	"fmt"
)

// selectAssetContract derives the expected immutable release asset set from the
// verified source commit provenance. Historical source commits (through
// v0.8.0) contain the standalone sonar-local packaging marker; future source
// commits omit it and publish only the four ci-report assets.
func selectAssetContract(ctx context.Context, client *Client, commitSHA string) (AssetContract, error) {
	if !isValidSHA(commitSHA) {
		return "", fmt.Errorf("cannot resolve release asset contract for invalid commit SHA %q", commitSHA)
	}
	exists, err := client.FileExistsAtCommit(ctx, commitSHA, standaloneSourceMarkerPath)
	if err != nil {
		return "", fmt.Errorf("resolve release asset contract from commit %s: %w", commitSHA, err)
	}
	if exists {
		return AssetContractStandalone, nil
	}
	return AssetContractLegacy, nil
}
