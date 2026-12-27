import { ChangeDetectionStrategy, Component } from '@angular/core';

@Component({
  selector: 'ci-ci-dashboard-root',
  standalone: true,
  template: `<main>CI Report</main>`,
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AppComponent {}
