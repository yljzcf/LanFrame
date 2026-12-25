'use strict';

$('#btn-help').onclick = () => S?.project && openHelp();
$('#btn-settings').onclick = () => S?.project && openSetup();

$('#tour').addEventListener('click', onTourClick);
$('#help').addEventListener('click', onHelpClick);
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape') return;
  if (!$('#help').hidden) closeHelp();
  else if (tour?.topic) closeTour();
});

parseLink();
refresh();
setInterval(refresh, 2000);
