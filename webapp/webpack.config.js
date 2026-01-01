const path = require('path');

module.exports = {
  entry: path.join(__dirname, 'src', 'index.ts'),
  output: {path: path.join(__dirname, 'dist'), filename: 'main.js'},
  resolve: {extensions: ['.ts', '.tsx', '.js']},
  module: {
    rules: [
      {
        test: /\.tsx?$/,
        use: {loader: 'ts-loader', options: {configFile: path.join(__dirname, 'tsconfig.json')}},
        exclude: /node_modules/,
      },
      {
        test: /\.css$/i,
        use: ['style-loader', 'css-loader'],
      }
    ],
  },
  externals: {react: 'React', 'react-dom': 'ReactDOM'},
};
